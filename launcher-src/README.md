# launcher-src

Исходники лаунчера Rust 263 (Go + lxn/walk). Эта структура нужна для
автосборки в GitHub Actions (`.github/workflows/release.yml`):

- `main.go`, `go.mod`, `go.sum`, `manifest.xml`, `rsrc.syso` — корень проекта;
- `a2s/` — пакет опроса серверов (A2S_INFO) и разбор servers.json/news.json;
- `assets/logo.png`, `assets/icon.ico` — логотип и иконка (вшиваются в exe);
- `assets/frames/` — фреймы карточек и кнопок (карточка выбранного сервера — жёлтая);
- `assets/icons/` — иконки меню и соцсетей.

Сборка: `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o ../Rust263Launcher.exe .`

## Как выпустить обновление (чтобы оно ДОШЛО до игроков)

Проверка обновления в лаунчере простая: `launcherVersion` из servers.json
сравнивается с версией, вшитой в exe при сборке (`-X main.launcherBuild`).
Обновление предлагается ТОЛЬКО если строки не равны.

1. Закоммить изменения в `launcher-src/**` — CI соберёт exe и вшьёт в него
   сегодняшнюю дату (UTC), обновит `launcherVersion` в servers.json,
   закоммитит exe в корень и создаст Release `v<версия>`.
2. НЕ перевыпускай исправления под старой меткой: замена exe в существующем
   релизе без смены `launcherVersion` ничего не даст — у игроков
   «04.12.2026 == 04.12.2026», и апдейт молча пропустится (случилось 04.12.2026).
3. Несколько релизов в один день — задай версию вручную при запуске workflow
   (например `05.12.2026-2`), тогда CI вшьёт её и пропишет в servers.json.
4. После релиза проверь: `servers.json` → `launcherVersion` = метке релиза,
   а raw-ссылка `launcherUrl` отдаёт новый exe.
