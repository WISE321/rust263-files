# launcher-src

Исходники лаунчера Rust 263 (Go + lxn/walk). Эта структура нужна для
автосборки в GitHub Actions (`.github/workflows/release.yml`):

- `main.go`, `go.mod`, `go.sum`, `manifest.xml`, `rsrc.syso` — корень проекта;
- `a2s/` — пакет опроса серверов (A2S_INFO) и разбор servers.json/news.json;
- `assets/logo.png`, `assets/icon.ico` — логотип и иконка (вшиваются в exe);
- `assets/frames/` — фреймы карточек и кнопок (карточка выбранного сервера — жёлтая);
- `assets/icons/` — иконки меню и соцсетей.

Сборка: `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o ../Rust263Launcher.exe .`
