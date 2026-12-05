// PrimeOptimizer — серверная оптимизация для приватного сервера Rust 263
// (протокол 2574.263.1, Oxide 2.0.6353, Windows-сервер под Wine).
//
// Что делает:
//   1. Периодическая чистка мусорных сущностей — выпавшие предметы, мешки с
//      лутом и трупы старше заданного возраста. Это главный рычаг FPS сервера
//      на малом онлайне: меньше сущностей в мире — быстрее тик и сохранение.
//   2. Пакетное удаление (лимит на один проход) — без лагов и резких скачков.
//   3. Стартовые консольные команды из конфига (тюнинг convars без правки
//      start.sh).
//   4. Консольные команды: optimizer.status, optimizer.clean, optimizer.save.
//
// Компиляционная устойчивость: код сознательно не опирается на конкретные
// классы игры (кроме базовых BaseNetworkable/BaseEntity) — типы сущностей
// фильтруются по ИМЕНИ КЛАССА из конфига. Это защищает от расхождений
// иерархии классов между билдами Rust: плагин компилируется на любой версии.
//
// Установка: положить файл в <сервер>/oxide/plugins/PrimeOptimizer.cs
// (скрипт server-scripts/install_oxide.sh делает это автоматически).

using System;
using System.Collections.Generic;
using System.Linq;
using Oxide.Core;
using Oxide.Plugins;

namespace Oxide.Plugins
{
    [Info("Prime Optimizer", "Prime Rust", "1.0.0")]
    [Description("Чистка выпавших предметов/мешков/трупов + стартовые convar-команды. Оптимизация сервера.")]
    public class PrimeOptimizer : RustPlugin
    {
        // ------------------------------------------------------------ конфиг

        private class ConfigData
        {
            public bool CleanupEnabled = true;

            // Возраст в минутах, после которого сущность удаляется.
            public int DroppedItemsLifetimeMin = 20;   // выпавшие предметы (дроп с земли)
            public int LootBagsLifetimeMin = 60;       // мешки с лутом после смерти игрока
            public int CorpsesLifetimeMin = 10;        // трупы игроков и NPC

            public int SweepIntervalSec = 60;          // период обхода
            public int MaxKillsPerSweep = 300;         // лимит удалений за проход (анти-лаг)

            public bool LogCleanups = true;            // писать в консоль, сколько удалено

            // Имена классов сущностей, считающихся «выпавшими предметами».
            public List<string> DroppedItemClassNames = new List<string>
            {
                "DroppedItemContainer", // мешок с лутом
                "DroppedItem",          // выпавший предмет на земле
            };

            // Сущности-«трупы» ищутся по подстроке в имени класса
            // (PlayerCorpse, NPCPlayerCorpse, …).
            public string CorpseClassNameSubstring = "Corpse";

            // Консольные команды, выполняемые один раз при старте сервера.
            // Примеры: "server.saveinterval 600", "server.idlekick 0"
            public List<string> ConsoleCommandsOnStartup = new List<string>();

            // Сущности, чьи имена классов содержат подстроку — никогда не удалять
            // (страховка от ложных совпадений).
            public List<string> NeverTouchClassNames = new List<string>
            {
                "Backpack", // рюкзаки игроков (плагины могут управлять ими отдельно)
            };
        }

        private ConfigData _config;

        protected override void LoadDefaultConfig()
        {
            _config = new ConfigData();
            SaveConfig();
            PrintWarning("Конфиг не найден/бит — создан со значениями по умолчанию.");
        }

        protected override void LoadConfig()
        {
            base.LoadConfig();
            try
            {
                _config = Config.ReadObject<ConfigData>();
            }
            catch
            {
                _config = null;
            }
            if (_config == null)
            {
                LoadDefaultConfig();
                return;
            }
            SaveConfig();
        }

        protected override void SaveConfig()
        {
            Config.WriteObject(_config, true);
        }

        // ------------------------------------------------------------ состояние

        // Первый раз, когда плагин увидел сущность (ulong = net ID).
        // Для сущностей, существовавших ДО загрузки плагина, отсчёт идёт с
        // момента первого обхода — они проживают полный срок, ничего не
        // удаляется «внезапно».
        private readonly Dictionary<ulong, DateTime> _firstSeen = new Dictionary<ulong, DateTime>();

        private DateTime _lastSweep = DateTime.MinValue;
        private int _lastSweepKills;
        private int _totalKills;
        private Timer _sweepTimer;

        // ------------------------------------------------------------ жизненный цикл

        private void Init()
        {
            // Регистрация до загрузки мира: хуки OnEntitySpawned активны сразу.
        }

        private void OnServerInitialized(bool initial)
        {
            // Стартовые команды из конфига (тюнинг convars без правки start.sh).
            if (_config.ConsoleCommandsOnStartup != null)
            {
                foreach (var cmd in _config.ConsoleCommandsOnStartup)
                {
                    if (string.IsNullOrWhiteSpace(cmd)) continue;
                    try
                    {
                        rust.RunServerCommand(cmd.Trim());
                        Puts("Выполнена стартовая команда: " + cmd.Trim());
                    }
                    catch (Exception ex)
                    {
                        PrintWarning("Стартовая команда не выполнена («{0}»): {1}", cmd.Trim(), ex.Message);
                    }
                }
            }

            if (_config.CleanupEnabled)
            {
                var interval = Math.Max(10, _config.SweepIntervalSec);
                _sweepTimer = timer.Every(interval, Sweep);
                Puts("Чистка включена: предметы {0} мин, мешки {1} мин, трупы {2} мин, обход каждые {3} с.",
                    _config.DroppedItemsLifetimeMin, _config.LootBagsLifetimeMin,
                    _config.CorpsesLifetimeMin, interval);
            }
            else
            {
                Puts("Чистка выключена в конфиге (CleanupEnabled = false) — плагин в режиме ожидания.");
            }

            Puts("Готов. Команды: optimizer.status | optimizer.clean | optimizer.save");
        }

        private void Unload()
        {
            if (_sweepTimer != null) _sweepTimer.Destroy();
            _firstSeen.Clear();
        }

        // ------------------------------------------------------------ хуки

        // Интересные сущности регистрируем сразу при спавне — тогда возраст
        // считается точно, а не с момента первого обхода.
        private void OnEntitySpawned(BaseNetworkable entity)
        {
            if (entity == null || !IsTracked(entity)) return;
            var id = entity.net?.ID.Value ?? 0;
            if (id == 0) return;
            if (!_firstSeen.ContainsKey(id))
            {
                _firstSeen[id] = DateTime.UtcNow;
            }
        }

        // ------------------------------------------------------------ чистка

        private bool IsTracked(BaseNetworkable entity)
        {
            var name = entity.GetType().Name;
            if (_config.NeverTouchClassNames != null)
            {
                foreach (var n in _config.NeverTouchClassNames)
                {
                    if (!string.IsNullOrEmpty(n) && name.Contains(n)) return false;
                }
            }
            if (!string.IsNullOrEmpty(_config.CorpseClassNameSubstring) &&
                name.Contains(_config.CorpseClassNameSubstring)) return true;
            if (_config.DroppedItemClassNames != null &&
                _config.DroppedItemClassNames.Contains(name)) return true;
            return false;
        }

        private void Sweep()
        {
            if (!_config.CleanupEnabled) return;
            _lastSweep = DateTime.UtcNow;
            _lastSweepKills = DoClean();
        }

        private int DoClean()
        {
            var now = DateTime.UtcNow;
            var max = Math.Max(1, _config.MaxKillsPerSweep);

            // Отдельные лимиты за проход, чтобы один тип не съел весь бюджет.
            var budget = new Dictionary<string, int>
            {
                { "item", Math.Max(1, max / 3) },
                { "bag", Math.Max(1, max / 3) },
                { "corpse", Math.Max(1, max / 3) },
            };

            // ФАЗА 1 — только сбор кандидатов. Удалять прямо во время foreach по
            // serverEntities нельзя: Kill убирает сущность из коллекции, и
            // перечисление падает с InvalidOperationException.
            // Ссылки на сущности храним напрямую: обе фазы выполняются в одном
            // кадре главного потока, между ними мир не меняется.
            var candidates = new List<KeyValuePair<ulong, BaseEntity>>(); // net ID -> сущность
            var seenThisSweep = new HashSet<ulong>();

            foreach (BaseNetworkable entity in BaseNetworkable.serverEntities)
            {
                if (entity == null || entity.net == null) continue;
                var id = entity.net.ID.Value;
                if (id == 0) continue;

                var kind = Classify(entity.GetType().Name);
                if (kind == null) continue;
                seenThisSweep.Add(id);

                DateTime firstSeen;
                if (!_firstSeen.TryGetValue(id, out firstSeen))
                {
                    _firstSeen[id] = now; // baseline: существующее живёт полный срок
                    continue;
                }

                var lifetimeMin = kind == "DroppedItem" ? _config.DroppedItemsLifetimeMin
                    : kind == "LootBag" ? _config.LootBagsLifetimeMin
                    : _config.CorpsesLifetimeMin;
                var bucket = kind == "DroppedItem" ? "item"
                    : kind == "LootBag" ? "bag"
                    : "corpse";

                if ((now - firstSeen).TotalMinutes < lifetimeMin) continue;
                if (budget[bucket] <= 0) continue;

                if (entity.IsDestroyed) continue; // уже умирает — не тратим лимит
                var asBase = entity as BaseEntity;
                if (asBase == null) continue;    // не BaseEntity — не трогаем
                candidates.Add(new KeyValuePair<ulong, BaseEntity>(id, asBase));
                budget[bucket]--;
                if (candidates.Count >= max) break;
            }

            // ФАЗА 2 — удаление вне итерации по коллекции сущностей.
            var kills = 0;
            var stats = new Dictionary<string, int>
            {
                { "DroppedItem", 0 },
                { "LootBag", 0 },
                { "Corpse", 0 },
            };
            foreach (var pair in candidates)
            {
                var kind = Classify(pair.Value.GetType().Name) ?? "Corpse";
                try
                {
                    if (pair.Value != null && !pair.Value.IsDestroyed)
                    {
                        pair.Value.Kill(BaseNetworkable.DestroyMode.None);
                        kills++;
                        stats[kind]++;
                        _firstSeen.Remove(pair.Key);
                    }
                }
                catch (Exception ex)
                {
                    PrintWarning("Не удалось удалить {0} #{1}: {2}", pair.Value.GetType().Name, pair.Key, ex.Message);
                }
            }

            // Подчищаем словарь: сущности, которых больше нет в мире.
            if (_firstSeen.Count > 20000)
            {
                foreach (var key in _firstSeen.Keys.Where(k => !seenThisSweep.Contains(k)).ToList())
                {
                    _firstSeen.Remove(key);
                }
                PrintWarning("Словарь отслеживания превысил 20000 записей — сброшены записи отсутствующих сущностей.");
            }

            if (_config.LogCleanups && kills > 0)
            {
                _totalKills += kills;
                Puts("Чистка: удалено {0} (предметы {1}, мешки {2}, трупы {3}). Всего за сессию: {4}.",
                    kills, stats["DroppedItem"], stats["LootBag"], stats["Corpse"], _totalKills);
            }
            return kills;
        }

        private string Classify(string typeName)
        {
            if (_config.DroppedItemClassNames != null && _config.DroppedItemClassNames.Contains(typeName))
            {
                return typeName == "DroppedItemContainer" ? "LootBag" : "DroppedItem";
            }
            if (!string.IsNullOrEmpty(_config.CorpseClassNameSubstring) &&
                typeName.Contains(_config.CorpseClassNameSubstring))
            {
                return "Corpse";
            }
            return null;
        }

        // ------------------------------------------------------------ команды

        [ConsoleCommand("optimizer.status")]
        private void CmdStatus(ConsoleSystem.Arg arg)
        {
            var alive = 0;
            foreach (BaseNetworkable entity in BaseNetworkable.serverEntities)
            {
                if (entity != null && IsTracked(entity)) alive++;
            }
            SendReply(arg, "PrimeOptimizer: чистка {0}; отслеживается {1} сущностей; всего удалено за сессию {2}; последний обход {3}.",
                _config.CleanupEnabled ? "включена" : "выключена", alive, _totalKills,
                _lastSweep == DateTime.MinValue ? "ещё не было" : _lastSweep.ToLocalTime().ToString("HH:mm:ss"));
        }

        [ConsoleCommand("optimizer.clean")]
        private void CmdClean(ConsoleSystem.Arg arg)
        {
            var kills = DoClean();
            SendReply(arg, "Ручная чистка завершена: удалено {0}.", kills);
        }

        [ConsoleCommand("optimizer.save")]
        private void CmdSave(ConsoleSystem.Arg arg)
        {
            SaveConfig();
            SendReply(arg, "Конфиг PrimeOptimizer сохранён.");
        }
    }
}
