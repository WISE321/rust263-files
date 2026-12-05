# DEPLOY — шпаргалка по обновлениям

## 1. Обновление КЛИЕНТА (событийное, когда загружаешь файлы — не по расписанию)

1. На своём ПК, где лежит архив клиента (напр. `D:\rust\rust_client_263.rar`):
   ```
   python3 tools/pack_client.py pack --input D:\rust\rust_client_263.rar --version 264
   ```
   → появится папка `release_client-264/` с частями по ~1.9 ГБ + `manifest.json` (SHA-256 всех частей и архива).

2. Публикация (нужен GitHub CLI, один раз: `gh auth login`):
   ```
   gh release create client-264 --draft --title "Клиент 264" --notes "Обновление"
   gh release upload client-264 release_client-264/* --clobber
   gh release edit client-264 --draft=false
   ```
   После публикации релиза лаунчеры игроков при следующем запуске увидят «доступна новая версия клиента» и скачают её сами (части, докачка, проверка SHA-256).

3. Завершающий шаг — обновить `client-manifest.json` в корне репо (лаунчер читает именно его):
   - **Если workflow включён** (см. п.2 ниже) — он сделает это сам при публикации релиза.
   - **Если workflow ещё не включён**:
     ```
     python3 tools/pack_client.py publish-manifest client-264
     ```
     и закинь полученный `client-manifest.json` в корень репо (Add file → Upload) — либо попроси ассистента: «запуши манифест из релиза client-264».

## 2. Включить workflow «Манифест клиента» (1 минута, один раз)

GitHub-интеграции ассистента запрещено писать в `.github/workflows/` (403), поэтому:

1. Открой в репо `.github/workflows` → Add file → Create new file → `client-release.yml`.
2. Вставь содержимое файла **`docs/client-release.workflow.yml`** (всё после строки-разделителя).
3. Commit changes.

Готово: дальше манифест будет обновляться автоматически при каждом релизе `client-*`.

## 3. Обновление ЛАУНЧЕРА

Просто пушь правки в `launcher-src/**` (или попроси ассистента). CI «Сборка лаунчера» сам:
- соберёт exe (версия = дата-время сборки, всегда уникальная — самообновление не «глотает» релизы);
- обновит `launcherVersion` в `servers.json`;
- создаст Release и положит exe в корень репо.

У игроков при запуске появится «доступна новая версия лаунчера» — обновится сам.

## 4. Сервер: Oxide + плагин оптимизации

На VPS (root):
```
curl -fsSL -o install_oxide.sh https://raw.githubusercontent.com/WISE321/rust263-files/main/server-scripts/install_oxide.sh
bash install_oxide.sh --dry-run   # показать план
bash install_oxide.sh             # останов → бэкап → Oxide 2.0.6353 → плагин → запуск
```
- Официальный Oxide под протокол 2574.263.1: OxideMod/Oxide.Rust **2.0.6353** (27.01.2025).
- Плагин: `server-plugin/PrimeOptimizer.cs` — чистка выпавших предметов/мешков/трупов (главный рычаг FPS сервера на малом онлайне) + стартовые convar-команды из конфига.
- Консоль сервера: `optimizer.status`, `optimizer.clean`, `optimizer.save`.
- Конфиг после первого запуска: `<сервер>/oxide/config/PrimeOptimizer.json`.
- Откат в любой момент: `bash install_oxide.sh --rollback` (бэкапы в `/opt/rust/backups/`).

## 5. Настройки графики у игроков

Настройки → «Графика — пресет оптимизации»: Низкая (макс FPS) / Средняя (баланс) / Высокая (красота) + лимит FPS.
Пресет пишется в `cfg/client.cfg` перед КАЖДЫМ запуском игры; чувствительность/звук/бинды не трогаются; «Не менять» = как выставлено в игре.
