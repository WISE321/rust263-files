# DEPLOY — шпаргалка по обновлениям

## 1. Обновление КЛИЕНТА (событийное, когда загружаешь файлы — не по расписанию)

1. На своём ПК, где лежит архив клиента (напр. `D:\rust\rust_client_263.rar`):
   ```
   python3 tools/pack_client.py pack --input D:\rust\rust_client_263.rar --version 264
   ```
   → появится папка `release_client-264/` с частями по ~1.9 ГБ + `manifest.json` (SHA-256 всех частей и архива).

2. Публикация (нужен GitHub CLI, один раз: `gh auth login`; если нет git.exe — добавляй `-R WISE321/rust263-files` к командам gh):
   ```
   gh release create client-264 --draft --title "Клиент 264" --notes "Обновление" -R WISE321/rust263-files
   gh release upload client-264 release_client-264/* --clobber -R WISE321/rust263-files
   gh release edit client-264 --draft=false -R WISE321/rust263-files
   ```
   После публикации релиза лаунчеры игроков при следующем запуске увидят «доступна новая версия клиента» и скачают её сами (части, докачка, проверка SHA-256).

3. Завершающий шаг — обновить `client-manifest.json` в корне репо (лаунчер читает именно его):
   - **Если workflow включён** (см. п.2 ниже) — он сделает это сам при публикации релиза.
   - **Если workflow ещё не включён**:
     ```
     python3 tools/pack_client.py publish-manifest client-264
     ```
     и закинь полученный `client-manifest.json` в корень репо (Add file → Upload) — либо попроси ассистента: «запуши манифест из релиза client-264».

## 1.5. Патч вместо 22 ГБ (инкрементальное обновление)

Игроки с уже установленной сборкой качают не весь клиент заново, а только изменившиеся
файлы. Патч готовится сравнением двух папок клиента по SHA-256 каждого файла
(`tools/make_update.py`, чистый Python, без зависимостей):

1. Собери новую сборку в отдельную папку (напр. `D:\rust\Rust263_new`), старую
   опубликованную не трогай (`D:\rust\Rust263`). В старой папке должен лежать
   `client_version.txt` с текущей версией (лаунчер сам его пишет после установки/обновления).
2. Собери патч:
   ```
   python tools/make_update.py diff --old-dir "D:\rust\Rust263" --new-dir "D:\rust\Rust263_new" --version 264 --tag client-264
   ```
   → `out_update/`: `update_263_to_264.zip` (если больше 1.9 ГБ — части .001, .002…),
   `update-manifest.json`, `README-ЗАЛИВКА.txt`. Локальный мусор в патч не попадает
   (`client_version.txt`, логи, дампы; доп. маски — `--exclude`).
3. Выложи ПОЛНУЮ сборку как в п.1–3 выше (свежие игроки качают её), а в ТОТ ЖЕ релиз
   добавь части патча:
   ```
   gh release upload client-264 out_update/update_263_to_264.zip --clobber
   ```
4. Влей патч в манифест и закинь `client-manifest.json` в корень репо (или попроси
   ассистента — «запуши client-manifest.json с патчем»):
   ```
   python tools/make_update.py merge --full release_client-264/manifest.json --update out_update/update-manifest.json --tag client-264
   ```
5. В `servers.json` подними `clientVersion` до `264` (workflow делает это сам).

Как это работает у игрока: лаунчер видит новую версию в servers.json → показывает
«Доступна новая версия клиента» → при подтверждении сверяет установленную версию
с `update.from` манифеста. Совпала — качает патч (мегабайты, с докачкой и проверкой
SHA-256), распаковывает поверх папки клиента, удаляет файлы из `remove` и пишет новую
метку версии. Версия не совпала (или клиента нет) — обычная полная загрузка по `parts`.
Если игра запущена, лаунчер сначала попросит её закрыть; сорванный апдейт оставляет
старый клиент рабочим — повторная попытка докачает патч с места разрыва.

### Сейчас: патч 263 → 263.1 (для игроков со старой/«ручной» установкой)

Ручные установки без метки версии лаунчер считает версией **263**, поэтому патч
собирается с `--from-version 263` — подойдёт и старым лаунчерным установкам,
и «ручным»:

```
python tools/make_update.py diff --old-dir "D:\rust\Rust263_old" --new-dir "D:\rust\Rust263_new" --version 263.1 --from-version 263 --tag client-263 --out-dir out_update
gh release upload client-263 "out_update/update_263_to_263.1.zip" --clobber -R WISE321/rust263-files
:: если папки release_client-263 с manifest.json уже нет — скачай её из релиза:
gh release download client-263 -p manifest.json -D release_client-263 -R WISE321/rust263-files
python tools/make_update.py merge --full release_client-263/manifest.json --update out_update/update-manifest.json --tag client-263 --out client-manifest.json
```

полученный `client-manifest.json` — в корень репо (или попроси ассистента:
«запуши client-manifest.json с патчем 263 → 263.1»). Папки: `Rust263_old` —
СТАРАЯ опубликованная сборка, `Rust263_new` — новая (с оптимизацией).
Важно: части патча заливаются в ТЕКУЩИЙ релиз `client-263`, версия в
servers.json (263.1) не меняется — менять её не нужно, уведомление игрокам
уже раздаётся. Без старой папки патч собрать нельзя — сравнивать не с чем;
тогда игроки со старой версией один раз качают полную сборку, а все
следующие обновления уже идут патчами.

## 2. Включить workflow «Манифест клиента» (1 минута, один раз)

GitHub-интеграции ассистента запрещено писать в `.github/workflows/` (403), поэтому:

1. Открой в репо `.github/workflows` → Add file → Create new file → `client-release.yml`.
2. Вставь содержимое файла **`docs/client-release.workflow.yml`** (всё после строки-разделителя).
3. Commit changes.

Готово: дальше манифест будет обновляться автоматически при каждом релизе `client-*`.

Если workflow вставлялся РАНЬШЕ — обнови его содержимое из `docs/client-release.workflow.yml`:
в копии из docs проставляются URL-ы и для частей патча (`update.parts`) — без этого
патч в манифесте от workflow останется без ссылок (ассистент пушить в `.github/workflows/`
не может, 403). Если патч вливается через `make_update.py merge --tag ...`, ссылки
проставляются и без workflow — обновлять не обязательно.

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
- Плагин: `server-plugin/PrimeOptimizer.cs` (v1.1.0):
  - чистка выпавших предметов/мешков/трупов — главный рычаг FPS сервера на малом онлайне;
  - **защита дропа в рейде**: возраст дропа/мешков/трупов отсчитывается от ПОСЛЕДНЕГО БОЯ рядом (радиус 60 м, память зоны 30 мин) — ресурсы, сброшенные на пол во время рейда, не исчезают, а после боя у игроков есть полный срок (60 мин) на сбор;
  - стартовый convar-пакет из конфига: `server.saveinterval 600`, `batching.colliders 0` (безопасные); опционально в конфиг: `nav_disable true` / `ai.think 0` (ломают животных — только осознанно);
  - опциональный ежедневный рестарт в фиксированный час UTC (`RestartDailyHourUtc`, по умолчанию выключен) — сбрасывает утечки памяти.
- Консоль сервера: `optimizer.status` (сущности, боевые зоны, статистика), `optimizer.clean`, `optimizer.save`.
- Конфиг после первого запуска: `<сервер>/oxide/config/PrimeOptimizer.json`.
- Откат в любой момент: `bash install_oxide.sh --rollback` (бэкапы в `/opt/rust/backups/`).

## 5. Настройки графики у игроков

Настройки → «Графика — пресет оптимизации»: Низкая (макс FPS) / Средняя (баланс) / Высокая (красота) + лимит FPS.
Пресет пишется в `cfg/client.cfg` перед КАЖДЫМ запуском игры; чувствительность/звук/бинды не трогаются; «Не менять» = как выставлено в игре.
