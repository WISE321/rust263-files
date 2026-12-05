// PrimeOptimizer — серверная оптимизация для приватного сервера Rust 263
// (протокол 2574.263.1, Oxide 2.0.6353, Windows-сервер под Wine).
//
// Что делает:
//   1. Периодическая чистка мусорных сущностей — выпавшие предметы, мешки с
//      лутом и трупы старше заданного возраста. Это главный рычаг FPS сервера
//      на малом онлайне: меньше сущностей в мире — быстрее тик, сетевой
//      апдейт и сохранение.
//   2. ЗАЩИТА ДРОПА В РЕЙДЕ. Возраст сущности отсчитывается не от момента
//      спавна, а от ПОСЛЕДНЕГО БОЯ рядом с ней. Хуки OnEntityTakeDamage /
//      OnEntityDeath отмечают бой на сетке ~25 м; пока рядом идёт бой и ещё
//      CombatZoneMemoryMin минут после него, срок жизни дропа/мешков/трупов
//      постоянно обнуляется. Когда бой стих, у игроков есть ПОЛНЫЙ срок
//      (по умолчанию 60 минут), чтобы собрать всё с пола. Рейдовые ресурсы,
//      сброшенные на пол «на сохранение», мгновенно не исчезают.
//   3. Пакетное удаление (лимит на один проход) — без лагов и скачков.
//   4. Стартовые консольные команды из конфига (тюнинг convars без правки
//      start.bat/start.sh). Рекомендованный безопасный набор вшит в дефолт:
//        server.saveinterval 600   — реже сохранение, меньше фризов на сейве
//        batching.colliders 0      — без ребатчинга коллайдеров при стройке
//          (аккуратно: включать (1) нужно только при >265000 сущностей —
//           лимит Unity; на нашем сервере 4500-карта такого не достигает)
//      Опционально — ЛОМАЮТ геймплей, включать только осознанно:
//        nav_disable true          — выключить NAV-меш (животные остановятся)
//        ai.think 0                — животные не реагируют и не дерутся
//      Также можно в start-файле: fps.max 30..100 (лимит FPS сервера),
//      decay.duration_* (ускорить распад брошенных баз = меньше сущностей).
//   5. Опциональный ежедневный рестарт в фиксированный час (UTC) через
//      global.restart — сбрасывает утечки памяти и фрагментацию кучи.
//   6. Консольные команды: optimizer.status, optimizer.clean, optimizer.save.
//
// Компиляционная устойчивость: типы сущностей фильтруются по ИМЕНИ КЛАССА
// из конфига; из игровых типов используются только стабильные
// BaseNetworkable / BaseEntity / BaseCombatEntity / BasePlayer / HitInfo и
// стандартные хуки Oxide. Плагин компилируется на любом билде.
//
// Установка: положить файл в <сервер>/oxide/plugins/PrimeOptimizer.cs
// (скрипт server-scripts/install_oxide.sh делает это автоматически).

using System;
using System.Collections.Generic;
using System.Linq;
using Oxide.Core;
using Oxide.Plugins;
using UnityEngine;

namespace Oxide.Plugins
{
    [Info("Prime Optimizer", "Prime Rust", "1.1.0")]
    [Description("Чистка дропа/мешков/трупов с защитой дропа в рейде, стартовые convar-команды, плановый рестарт.")]
    public class PrimeOptimizer : RustPlugin
    {
        // ------------------------------------------------------------ конфиг

        private class ConfigData
        {
            public bool CleanupEnabled = true;

            // Возраст в минутах, после которого сущность удаляется.
            // Отсчёт идёт от последнего боя рядом (см. защиту дропа в рейде),
            // а не от момента появления.
            public int DroppedItemsLifetimeMin = 60;   // выпавшие предметы (дроп с земли)
            public int LootBagsLifetimeMin = 60;       // мешки с лутом (DroppedItemContainer)
            public int CorpsesLifetimeMin = 10;        // трупы игроков и NPC

            public int SweepIntervalSec = 60;          // период обхода
            public int MaxKillsPerSweep = 300;         // лимит удалений за проход (анти-лаг)

            public bool LogCleanups = true;            // писать в консоль, сколько удалено

            // --- защита дропа в рейде -----------------------------------
            public bool CombatProtectionEnabled = true;
            public int CombatZoneRadiusM = 60;         // «рядом» = в этом радиусе от дропа
            public int CombatZoneMemoryMin = 30;       // сколько минут после боя зона активна
            public int CombatCellSizeM = 25;           // размер ячейки сетки боя
            public int CombatCellThrottleSec = 5;      // не чаще этой частоты писать ячейку

            // Имена классов сущностей, считающихся «выпавшими предметами».
            public List<string> DroppedItemClassNames = new List<string>
            {
                "DroppedItemContainer", // мешок с лутом / брошенный рюкзак вещей
                "DroppedItem",          // выпавший предмет на земле
            };

            // Сущности-«трупы» ищутся по подстроке в имени класса
            // (PlayerCorpse, NPCPlayerCorpse, …).
            public string CorpseClassNameSubstring = "Corpse";

            // Консольные команды, выполняемые один раз при старте сервера.
            // Дефолт — безопасный рекомендованный набор; навредить не может.
            public List<string> ConsoleCommandsOnStartup = new List<string>
            {
                "server.saveinterval 600",
                "batching.colliders 0",
            };

            // Ежедневный плановый рестарт в этот час UTC (0..23).
            // -1 = выключено. Рестарт сбрасывает утечки памяти.
            // global.restart сам предупреждает игроков перед перезапуском.
            public int RestartDailyHourUtc = -1;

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
                // Newtonsoft десериализует в новый ConfigData(): поля, которых нет
                // в старом JSON, остаются со значениями по умолчанию из класса —
                // старые конфиги получают новые настройки без правок руками.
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
        private readonly Dictionary<ulong, DateTime> _firstSeen = new Dictionary<ulong, DateTime>();

        // Сетка боевых зон: ключ ячейки -> время последнего зафиксированного боя.
        private readonly Dictionary<long, DateTime> _combatZones = new Dictionary<long, DateTime>();
        private const int MaxCombatCells = 2000; // защита памяти: выше — чистим старое

        private DateTime _lastSweep = DateTime.MinValue;
        private int _lastSweepKills;
        private int _totalKills;
        private Timer _sweepTimer;
        private Timer _restartTimer;
        private DateTime _lastRestartDay = DateTime.MinValue.Date;

        // ------------------------------------------------------------ жизненный цикл

        private void Init()
        {
            // Регистрация до загрузки мира: хуки активны сразу.
        }

        private void OnServerInitialized(bool initial)
        {
            // Стартовые команды из конфига (тюнинг convars без правки start-файла).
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

            if (_config.CombatProtectionEnabled)
            {
                Puts("Защита дропа в рейде включена: радиус {0} м, память боя {1} мин. " +
                     "Дроп/мешки/трупы рядом с боем живут, пока бой идёт + полный срок после него.",
                    _config.CombatZoneRadiusM, _config.CombatZoneMemoryMin);
            }

            if (_config.RestartDailyHourUtc >= 0 && _config.RestartDailyHourUtc <= 23)
            {
                _restartTimer = timer.Every(30, CheckScheduledRestart);
                Puts("Плановый рестарт: ежедневно в {0:00}:00 UTC (global.restart).",
                    _config.RestartDailyHourUtc);
            }

            Puts("Готов. Команды: optimizer.status | optimizer.clean | optimizer.save");
        }

        private void Unload()
        {
            if (_sweepTimer != null) _sweepTimer.Destroy();
            if (_restartTimer != null) _restartTimer.Destroy();
            _firstSeen.Clear();
            _combatZones.Clear();
        }

        // ------------------------------------------------------------ боевые зоны

        private static long CellKey(int ix, int iz)
        {
            // Диапазон координат нашей карты (4500 м) даёт ix/iz в пределах пары
            // сотен — коллизий у этой формулы нет.
            return (long)ix * 1000003L + iz;
        }

        // Хук Oxide: любой урон сущности (игрок, блок, животное).
        // Фиксируем только бой, где атакующий — реальный игрок: это дёшево и
        // покрывает и PvP, и рейд стен (атака по BuildingBlock).
        private void OnEntityTakeDamage(BaseCombatEntity entity, HitInfo info)
        {
            RecordCombat(entity, info);
        }

        // Хук Oxide: смерть сущности. Дополняет damage-хук (финальный удар).
        private void OnEntityDeath(BaseCombatEntity entity, HitInfo info)
        {
            RecordCombat(entity, info);
        }

        private void RecordCombat(BaseCombatEntity victim, HitInfo info)
        {
            if (!_config.CombatProtectionEnabled || victim == null) return;

            BasePlayer attacker = null;
            try { attacker = info != null ? info.InitiatorPlayer : null; } catch { }
            if (attacker == null)
            {
                try { attacker = info != null ? info.Initiator as BasePlayer : null; } catch { }
            }
            if (attacker == null) return;       // не игрок (животное, падение, яд)
            if (attacker == victim) return;     // самоповреждение — не бой

            Vector3 pos;
            try { pos = victim.transform.position; } catch { return; }

            var now = DateTime.UtcNow;
            var cell = Math.Max(1, _config.CombatCellSizeM);
            var key = CellKey((int)Math.Floor(pos.x / cell), (int)Math.Floor(pos.z / cell));

            DateTime prev;
            if (_combatZones.TryGetValue(key, out prev) &&
                (now - prev).TotalSeconds < Math.Max(1, _config.CombatCellThrottleSec))
            {
                return; // троттлинг: ячейку пишем не чаще N секунд
            }
            _combatZones[key] = now;

            if (_combatZones.Count > MaxCombatCells) PruneCombatZones(now);
        }

        private void PruneCombatZones(DateTime now)
        {
            var maxAgeMin = Math.Max(1, _config.CombatZoneMemoryMin);
            var stale = _combatZones.Where(p => (now - p.Value).TotalMinutes > maxAgeMin).ToList();
            foreach (var p in stale) _combatZones.Remove(p.Key);

            // Если всё ещё много (долгий бой в сотне точек) — режем самые старые.
            while (_combatZones.Count > MaxCombatCells)
            {
                var oldest = default(KeyValuePair<long, DateTime>);
                var found = false;
                foreach (var p in _combatZones)
                {
                    if (!found || p.Value < oldest.Value) { oldest = p; found = true; }
                }
                if (!found) break;
                _combatZones.Remove(oldest.Key);
            }
        }

        // Время последнего боя рядом с точкой (приблизительно, по сетке ячеек).
        private DateTime LastCombatNear(Vector3 pos)
        {
            var cell = Math.Max(1, _config.CombatCellSizeM);
            var n = (int)Math.Ceiling(_config.CombatZoneRadiusM / (double)cell);
            var ix = (int)Math.Floor(pos.x / cell);
            var iz = (int)Math.Floor(pos.z / cell);

            var best = DateTime.MinValue;
            for (var dx = -n; dx <= n; dx++)
            {
                for (var dz = -n; dz <= n; dz++)
                {
                    DateTime t;
                    if (_combatZones.TryGetValue(CellKey(ix + dx, iz + dz), out t) && t > best)
                    {
                        best = t;
                    }
                }
            }
            return best;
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

                var asBase = entity as BaseEntity;
                if (asBase == null) continue;    // не BaseEntity — не трогаем
                if (entity.IsDestroyed) continue; // уже умирает — не тратим лимит

                // Возраст от ПОСЛЕДНЕГО БОЯ рядом: пока рядом дерутся, срок не тикает.
                var start = firstSeen;
                if (_config.CombatProtectionEnabled)
                {
                    Vector3 pos;
                    var hasPos = true;
                    try { pos = asBase.transform.position; } catch { hasPos = false; pos = Vector3.zero; }
                    if (hasPos)
                    {
                        var last = LastCombatNear(pos);
                        if (last > start) start = last;
                    }
                }

                var lifetimeMin = kind == "DroppedItem" ? _config.DroppedItemsLifetimeMin
                    : kind == "LootBag" ? _config.LootBagsLifetimeMin
                    : _config.CorpsesLifetimeMin;
                var bucket = kind == "DroppedItem" ? "item"
                    : kind == "LootBag" ? "bag"
                    : "corpse";

                if ((now - start).TotalMinutes < lifetimeMin) continue;
                if (budget[bucket] <= 0) continue;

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

        // ------------------------------------------------------------ рестарт

        private void CheckScheduledRestart()
        {
            var now = DateTime.UtcNow;
            if (now.Hour != _config.RestartDailyHourUtc || now.Minute != 0) return;
            if (_lastRestartDay == now.Date) return; // уже делали сегодня

            _lastRestartDay = now.Date;
            Puts("Плановый рестарт ({0:00}:00 UTC): global.restart (игроки получат предупреждение в игре).",
                _config.RestartDailyHourUtc);
            try
            {
                rust.RunServerCommand("global.restart");
            }
            catch (Exception ex)
            {
                PrintWarning("global.restart не выполнен: {0}", ex.Message);
            }
        }

        // ------------------------------------------------------------ команды

        [ConsoleCommand("optimizer.status")]
        private void CmdStatus(ConsoleSystem.Arg arg)
        {
            var alive = 0;
            var total = -1;
            try
            {
                total = BaseNetworkable.serverEntities.Count;
            }
            catch
            {
                total = -1;
            }
            foreach (BaseNetworkable entity in BaseNetworkable.serverEntities)
            {
                if (entity != null && IsTracked(entity)) alive++;
            }

            var activeZones = 0;
            if (_config.CombatProtectionEnabled)
            {
                var memory = Math.Max(1, _config.CombatZoneMemoryMin);
                activeZones = _combatZones.Values.Count(t => (DateTime.UtcNow - t).TotalMinutes <= memory);
            }

            SendReply(arg,
                "PrimeOptimizer 1.1.0: чистка {0}; сущностей в мире {1}; отслеживается {2}; " +
                "боевых зон активных {3}; удалено за сессию {4}; последний обход {5}; рестарт {6}.",
                _config.CleanupEnabled ? "включена" : "выключена",
                total < 0 ? "?" : total.ToString(),
                alive,
                _config.CombatProtectionEnabled ? activeZones.ToString() : "выкл",
                _totalKills,
                _lastSweep == DateTime.MinValue ? "ещё не было" : _lastSweep.ToLocalTime().ToString("HH:mm:ss"),
                _config.RestartDailyHourUtc >= 0 && _config.RestartDailyHourUtc <= 23
                    ? string.Format("{0:00}:00 UTC", _config.RestartDailyHourUtc)
                    : "выключен");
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
