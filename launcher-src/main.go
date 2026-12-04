// Rust 263 Launcher — лаунчер приватного сервера Rust (билд 263).
// Компоновка как у референс-лаунчера (Tirify-стиль), но БЕЗ правой панели:
// слева — меню с секциями РАЗДЕЛЫ (СЕРВЕРА / НОВОСТИ / ЗАГРУЗКИ) и ПРОЧЕЕ
// (DISCORD, TELEGRAM, ОБНОВИТЬ, НАСТРОЙКИ), справа — контент: шапка с поиском,
// список карточек серверов с чипами и пилюлей игроков, внизу градиентная
// ИГРАТЬ. Палитра красно-оранжевая вместо фиолетовой.
package main

import (
    "archive/zip"
    "bytes"
    "encoding/json"
    "errors"
    "fmt"
    "image/png"
    "io"
    "net"
    "net/http"
    "net/url"
    "os"
    "os/exec"
    "path/filepath"
    "strconv"
    "strings"
    "sync"
    "sync/atomic"
    "time"
    "unsafe"

    "embed"

    "rust263launcher/a2s"

    "github.com/lxn/walk"
    "github.com/lxn/win"
    dec "github.com/lxn/walk/declarative"
    "github.com/nwaples/rardecode/v2"
    "golang.org/x/sys/windows"
)

// ---------------------------------------------------------------- палитра

// launcherBuild — версия сборки (видна внизу меню, сравнивается с launcherVersion
// из servers.json). По умолчанию «dev»: CI всегда вшивает настоящую версию
// через -ldflags "-X main.launcherBuild=ВЕРСИЯ" (см. release.yml); локальная
// сборка без ldflags честно помечается dev и видит доступный апдейт.
var launcherBuild = "dev"

const (
    maxServers = 8

    // defaultServersURL — конфиг по умолчанию (GitHub-репозиторий админа).
    // Для смены хостинга достаточно поменять этот URL или поле в настройках.
    defaultServersURL = "https://raw.githubusercontent.com/WISE321/rust263-files/main/servers.json"

    // defaultNewsURL — новости вкладки НОВОСТИ (правятся на GitHub).
    defaultNewsURL = "https://raw.githubusercontent.com/WISE321/rust263-files/main/news.json"

    // defaultClientURL — прямой URL архива клиента на gofile (файл
    // rust_client_263.rar, ~22.4 ГБ). gofile отдаёт файл только с
    // авторизацией гостя — лаунчер сам получает токен (gofileGuestToken).
    // Приоритет у downloadUrl из servers.json; в настройках лаунчера
    // ссылку менять нельзя.
    defaultClientURL = "https://store-eu-par-13.gofile.io/download/web/cb4eec8a-a16c-43c7-b330-05b899277053/rust_client_263.rar"
)

// logoPNG — логотип лаунчера, вшивается в exe на этапе сборки (go:embed).

//go:embed assets/logo.png
var logoPNG []byte

// iconFS — иконки интерфейса, вшиты в exe.

//go:embed assets/icons/*.png
var iconFS embed.FS

var (
    // Схема v4 (как у референс-лаунчера, правая панель удалена): тёмное окно,
    // слева — меню с секциями, справа — контент со списком карточек; карточки
    // тёмные с тонкой обводкой (выбранная — жёлтая заливка, фрейм card_sel), чипы с
    // тёмно-оранжевой заливкой, нижняя ИГРАТЬ — градиентная (фреймы см.
    // loadFrames). Палитра красно-оранжевая вместо фиолетовой у референса.
    colBg       = walk.RGB(0x0A, 0x0A, 0x0C) // фон окна
    colSide     = walk.RGB(0x0C, 0x0C, 0x0F) // левое меню
    colContent  = walk.RGB(0x12, 0x10, 0x11) // зона контента
    colInk      = walk.RGB(0x14, 0x11, 0x12) // поиск/новости
    colPill     = walk.RGB(0x2A, 0x18, 0x10) // пилюля игроков
    colChip     = walk.RGB(0x2E, 0x1A, 0x10) // чипы (карта/пинг/IP)
    colMenuSel  = walk.RGB(0x24, 0x17, 0x13) // выбранный пункт меню
    colTrack    = walk.RGB(0x17, 0x10, 0x0A) // колея прогресса
    colBtnDark  = walk.RGB(0x10, 0x10, 0x13) // чёрные кнопки
    colAccent   = walk.RGB(0xCE, 0x42, 0x2B) // ржавый (фирменный Rust)
    colAccentHi = walk.RGB(0xE8, 0x61, 0x1A) // ржавый ярче
    colGradEnd  = walk.RGB(0xB0, 0x26, 0x1A) // красный — конец градиента
    colText     = walk.RGB(0xEA, 0xE8, 0xE4)
    colTextDim  = walk.RGB(0xA8, 0xA2, 0x98)
    colOk       = walk.RGB(0x71, 0xC1, 0x4B) // онлайн
    colBad      = walk.RGB(0xD9, 0x4B, 0x3B) // оффлайн / предупреждение
    colWarn     = walk.RGB(0xE2, 0xA5, 0x2E) // объявления
    colOnYellow = walk.RGB(0x26, 0x1B, 0x08) // тёмный текст на жёлтой карточке
    colWhite    = walk.RGB(0xFF, 0xFF, 0xFF)
)

// loadLogo декодирует вшитый PNG в walk.Bitmap (nil — если что-то пошло не так,
// тогда показываем текстовый логотип).
func loadLogo() *walk.Bitmap {
    img, err := png.Decode(bytes.NewReader(logoPNG))
    if err != nil {
        return nil
    }
    b, err := walk.NewBitmapFromImageForDPI(img, 96)
    if err != nil {
        return nil
    }
    return b
}

// loadIcons вшитые иконки интерфейса (имя -> Bitmap).
func loadIcons() map[string]*walk.Bitmap {
    m := make(map[string]*walk.Bitmap)
    entries, err := iconFS.ReadDir("assets/icons")
    if err != nil {
        return m
    }
    for _, e := range entries {
        name := strings.TrimSuffix(e.Name(), ".png")
        data, err := iconFS.ReadFile("assets/icons/" + e.Name())
        if err != nil {
            continue
        }
        img, err := png.Decode(bytes.NewReader(data))
        if err != nil {
            continue
        }
        if b, err := walk.NewBitmapFromImageForDPI(img, 96); err == nil {
            m[name] = b
        }
    }
    return m
}

// ---------------------------------------------------------------- PNG-фреймы

//go:embed assets/frames/*.png
var frameFS embed.FS

// frames — заготовки карточек/кнопок/прогресса: скруглённые прямоугольники
// (карточка тёмная с обводкой, ИГРАТЬ с градиентной заливкой, чёрные кнопки
// с градиентной обводкой); углы прозрачные. Ключи: card, card_sel, play,
// btn, track, fill.
var frames = map[string]*walk.Bitmap{}

func loadFrames() {
    entries, err := frameFS.ReadDir("assets/frames")
    if err != nil {
        return
    }
    for _, e := range entries {
        data, err := frameFS.ReadFile("assets/frames/" + e.Name())
        if err != nil {
            continue
        }
        img, err := png.Decode(bytes.NewReader(data))
        if err != nil {
            continue
        }
        if b, err := walk.NewBitmapFromImageForDPI(img, 96); err == nil {
            frames[strings.TrimSuffix(e.Name(), ".png")] = b
        }
    }
}

// шрифты для Paint-отрисовки (создаются до построения UI)
var (
    wfUI    *walk.Font // обычный 9pt
    wfBold  *walk.Font // полужирный 9pt
    wfName  *walk.Font // имя сервера на карточке
    wfChip  *walk.Font // чипы
    wfPill  *walk.Font // пилюля игроков
    wfMenu  *walk.Font // пункты левого меню
    wfCard  *walk.Font // резерв: полужирный 10pt
    wfBig   *walk.Font // ИГРАТЬ
    wfBigDL *walk.Font // СКАЧАТЬ КЛИЕНТ
)

// кисти для Paint (пилюля, чипы, подложка меню)
var (
    brushPill     walk.Brush
    brushAccentHi walk.Brush
    brushChip     walk.Brush
    brushMenuSel  walk.Brush
)

func initPaint() {
    mk := func(family string, pt int, style walk.FontStyle) *walk.Font {
        f, err := walk.NewFont(family, pt, style)
        if err != nil {
            panic(err)
        }
        return f
    }
    wfUI = mk("Segoe UI", 9, 0)
    wfBold = mk("Segoe UI", 9, walk.FontBold)
    wfName = mk("Segoe UI", 11, walk.FontBold)
    wfChip = mk("Segoe UI", 8, 0)
    wfPill = mk("Segoe UI", 9, walk.FontBold)
    wfMenu = mk("Segoe UI", 10, 0)
    wfCard = mk("Segoe UI", 10, walk.FontBold)
    wfBig = mk("Arial Black", 15, walk.FontBold)
    wfBigDL = mk("Arial Black", 13, walk.FontBold)
    brushPill = mustBrush(colPill)
    brushAccentHi = mustBrush(colAccentHi)
    brushChip = mustBrush(colChip)
    brushMenuSel = mustBrush(colMenuSel)
}

func mustBrush(c walk.Color) walk.Brush {
    b, err := walk.NewSolidColorBrush(c)
    if err != nil {
        panic(err)
    }
    return b
}

// decBrush адаптирует walk.Brush к declarative.Brush для UI-литералов
// (поле Background у виджетов declarative требует свой интерфейс с Create).
type decBrush struct{ b walk.Brush }

func (w decBrush) Create() (walk.Brush, error) { return w.b, nil }

func dB(c walk.Color) decBrush { return decBrush{mustBrush(c)} }

// runtime-кисти для Paint-заливки и SetBackground
var (
    brushAccent  = mustBrush(colAccent)
    brushBtnDark = mustBrush(colBtnDark)
    brushSide    = mustBrush(colSide)    // фон левого меню
    brushContent = mustBrush(colContent) // фон зоны контента
)

// clearPaint — заливает фоном ВЕСЬ буфер виджета, а не только clip-область.
// walk в CustomWidget.bufferedPaint читает из буфера прямоугольник, который при
// частичной перерисовке шире нарисованного (BitBlt с src = clip), и на экран
// попадала неинициализированная память: «призраки» иконок в меню и мусор в
// прозрачных углах PNG-фреймов. По контракту walk PaintFunc сама чистит фон —
// явная заливка это и делает.
func clearPaint(canvas *walk.Canvas, cwRef **walk.CustomWidget, brush walk.Brush, bounds walk.Rectangle) {
    r := bounds
    if cwRef != nil && *cwRef != nil {
        if w := (*cwRef).Width(); w > r.Width {
            r.Width = w
        }
        if h := (*cwRef).Height(); h > r.Height {
            r.Height = h
        }
    }
    _ = canvas.FillRectanglePixels(brush, r)
}

var (
    fontTitle    = dec.Font{Family: "Arial Black", PointSize: 16}
    fontHeader   = dec.Font{Family: "Segoe UI", PointSize: 14, Bold: true}
    fontSection  = dec.Font{Family: "Segoe UI", PointSize: 8, Bold: true}
    fontSubtitle = dec.Font{Family: "Segoe UI", PointSize: 8}
    fontUI       = dec.Font{Family: "Segoe UI", PointSize: 9}
    fontUIBold   = dec.Font{Family: "Segoe UI", PointSize: 9, Bold: true}
)

// ---------------------------------------------------------------- модель

type Settings struct {
    GameDir     string `json:"gameDir"`
    DownloadURL string `json:"downloadUrl"`
    ServersURL  string `json:"serversUrl"`
    NewsURL     string `json:"newsUrl"`    // свой news.json (пусто = вшитый GitHub)
    LastServer  string `json:"lastServer"` // host:port последнего сервера
}

type cardWidgets struct {
    root    *walk.CustomWidget
    name    string // данные карточки рисуются в Paint (см. serverCard)
    chips   []string
    players string
    dotCol  walk.Color
    shown   bool // есть ли строка данных (участвует в поиске)
}

type App struct {
    mw             *walk.MainWindow
    status         *walk.Label
    playersLbl     *walk.Label
    lblUpdate      *walk.Label
    lblLauncherUpd *walk.Label
    verLocal       *walk.Label
    verRemote      *walk.Label
    newsEdit       *walk.TextEdit
    searchEdit     *walk.LineEdit // поиск по серверам в шапке
    logoView       *walk.ImageView
    logoText       *walk.Label
    pb             *walk.CustomWidget
    playBtn        *walk.CustomWidget
    dlBtn          *walk.CustomWidget
    cancelBtn      *walk.CustomWidget
    launcherBtn    *walk.CustomWidget // «ОБНОВИТЬ ЛАУНЧЕР» (видна при апдейте)
    updateBar      *walk.CustomWidget // полоса «доступно обновление» внизу окна

    // вкладки и сайдбар
    pageNews, pageDl, pageSrv *walk.Composite
    tabNews, tabDl, tabSrv    *walk.CustomWidget
    discordBtn, telegramBtn   *walk.CustomWidget
    settingsBtn, refreshBtn   *walk.CustomWidget

    cards [maxServers]cardWidgets

    settings    Settings
    servers     []a2s.Server
    state       map[int]a2s.ServerInfo
    remote      a2s.Config     // конфиг с сервера: downloadUrl, notice, clientVersion, discord, telegram
    newsItems   []a2s.NewsItem // новости из news.json (GitHub, правятся админом)
    busy        int32          // 1 = идёт скачивание
    updateAsked int32          // авто-вопрос «обновить лаунчер?» уже был (1 раз за сессию)
    cancelDL    atomic.Bool
    mu          sync.Mutex // защищает servers, state и remote

    selIdx       int
    activeTab    string // news | dl | srv
    filter       string // поиск по имени сервера (шапка СЕРВЕРА), нижний регистр
    lastPct      int32
    lastClick    time.Time
    lastClickIdx int
}

var defaultServers = []a2s.Server{
    {Name: "Rust 263 Private", Host: "127.0.0.1", Port: 28015},
}

// ---------------------------------------------------------------- пути/файлы

func appDir() string {
    base, err := os.UserConfigDir()
    if err != nil {
        return "."
    }
    return filepath.Join(base, "Rust263Launcher")
}

func settingsPath() string     { return filepath.Join(appDir(), "settings.json") }
func serversCachePath() string { return filepath.Join(appDir(), "servers_cache.json") }

// launcherSeenPath — отметка «эту версию лаунчера мы уже ставили». Страховка
// от бесконечного цикла обновлений: если чья-то сборка вышла без вшитой
// версии, после обновления она опять увидит «чужую» версию в servers.json и
// снова предложит обновиться. Отметка это пресекает: предложение появляется
// только на ту версию, которой ещё не было.
func launcherSeenPath() string { return filepath.Join(appDir(), "launcher_version.txt") }

func readLauncherSeen() string {
    data, err := os.ReadFile(launcherSeenPath())
    if err != nil {
        return ""
    }
    return strings.TrimSpace(string(data))
}

func writeLauncherSeen(ver string) {
    _ = os.MkdirAll(appDir(), 0o755)
    _ = os.WriteFile(launcherSeenPath(), []byte(ver), 0o644)
}

// versionFilePath — метка версии клиента, лаунчер записывает её после
// успешной распаковки и сверяет с clientVersion из servers.json.
func versionFilePath(dir string) string { return filepath.Join(dir, "client_version.txt") }

func localVersion(dir string) string {
    data, err := os.ReadFile(versionFilePath(dir))
    if err != nil {
        return ""
    }
    return strings.TrimSpace(string(data))
}

func loadSettings() Settings {
    s := Settings{GameDir: `C:\Rust263`}
    data, err := os.ReadFile(settingsPath())
    if err == nil {
        _ = json.Unmarshal(data, &s)
    }
    // Ссылки (клиент/серверы/новости) из settings.json больше не читаются:
    // они зашиты в лаунчер и правятся только в репозитории (servers.json) —
    // так их нельзя сломать через чужой settings.json.
    s.DownloadURL, s.ServersURL, s.NewsURL = "", "", ""
    if s.GameDir == "" {
        s.GameDir = `C:\Rust263`
    }
    return s
}

func saveSettings(s Settings) error {
    _ = os.MkdirAll(appDir(), 0o755)
    data, _ := json.MarshalIndent(s, "", "  ")
    return os.WriteFile(settingsPath(), data, 0o644)
}

func loadConfig(a *App) a2s.Config {
    // Ссылки из settings.json больше не читаются (URL зашиты в лаунчер),
    // поэтому настройка здесь всегда пуста — обязательно подставляем вшитый
    // GitHub, иначе servers.json вообще не скачивается и апдейты не приходят.
    url := a.settings.ServersURL
    if url == "" {
        url = defaultServersURL
    }
    cfg, ok := a2s.FetchConfig(url)
    if !ok {
        // raw.githubusercontent.com у части провайдеров недоступен целиком:
        // пробуем зеркало jsDelivr, чтобы апдейт и список серверов дошли всегда
        if m := a2s.MirrorURL(url); m != "" {
            if cfg2, ok2 := a2s.FetchConfig(m); ok2 {
                cfg, ok = cfg2, true
            }
        }
    }
    if ok {
        _ = os.WriteFile(serversCachePath(), mustJSON(cfg), 0o644)
        return cfg
    }
    if data, err := os.ReadFile(serversCachePath()); err == nil {
        if cfg, err := a2s.ParseConfig(data); err == nil {
            return cfg
        }
    }
    return a2s.Config{Servers: defaultServers}
}

// effectiveDownloadURL: ссылка из servers.json (пульт админа) приоритетнее
// зашитой (в настройках лаунчера ссылок больше нет)
// при переезде на хостинг игрокам ничего менять не нужно.
func (a *App) effectiveDownloadURL() string {
    a.mu.Lock()
    defer a.mu.Unlock()
    if a.remote.DownloadURL != "" {
        return a.remote.DownloadURL
    }
    return defaultClientURL
}

func (a *App) effectiveVersion() string {
    a.mu.Lock()
    defer a.mu.Unlock()
    return a.remote.ClientVersion
}

func mustJSON(v interface{}) []byte {
    b, _ := json.MarshalIndent(v, "", "  ")
    return b
}

// ---------------------------------------------------------------- Steam/запуск

func steamRunning() bool {
    out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq steam.exe", "/NH").Output()
    if err != nil {
        return true // не смогли проверить — не пугаем игрока
    }
    return strings.Contains(strings.ToLower(string(out)), "steam.exe")
}

func openURL(url string) error {
    return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

func (a *App) saveLastServer(srv a2s.Server) {
    a.settings.LastServer = net.JoinHostPort(srv.Host, strconv.Itoa(srv.Port))
    _ = saveSettings(a.settings)
}

func (a *App) play(srv a2s.Server) {
    if atomic.LoadInt32(&a.busy) == 1 {
        a.syncStatus("Дождитесь окончания скачивания.")
        return
    }
    exe := filepath.Join(a.settings.GameDir, "RustClient.exe")
    if _, err := os.Stat(exe); err != nil {
        r := walk.MsgBox(a.mw, "Клиент не найден",
            fmt.Sprintf("RustClient.exe не найден в папке:\n%s\n\nСкачать клиент сейчас?", a.settings.GameDir),
            walk.MsgBoxYesNo|walk.MsgBoxIconQuestion)
        if r == walk.DlgCmdYes {
            a.startDownload()
        }
        return
    }
    if !steamRunning() {
        r := walk.MsgBox(a.mw, "Steam не запущен",
            "Для игры нужен запущенный Steam и лицензия Rust.\nОткрыть Steam сейчас?",
            walk.MsgBoxYesNo|walk.MsgBoxIconWarning)
        if r == walk.DlgCmdYes {
            _ = exec.Command("cmd", "/c", "start", "", "steam://open/main").Start()
        }
    }
    a.saveLastServer(srv)
    cmd := exec.Command(exe, "+connect", net.JoinHostPort(srv.Host, strconv.Itoa(srv.Port)))
    cmd.Dir = a.settings.GameDir
    if err := cmd.Start(); err != nil {
        walk.MsgBox(a.mw, "Ошибка", "Не удалось запустить игру: "+err.Error(), walk.MsgBoxIconError)
        return
    }
    a.syncStatus("Игра запускается и подключается к " + srv.Host + ":" + strconv.Itoa(srv.Port))
}

func (a *App) copyIP(idx int) {
    srv, ok := a.serverAt(idx)
    if !ok {
        return
    }
    addr := net.JoinHostPort(srv.Host, strconv.Itoa(srv.Port))
    if err := walk.Clipboard().SetText(addr); err == nil {
        a.syncStatus("IP скопирован в буфер: " + addr)
    }
}

// openLink — кликабельные ссылки на Discord и Telegram (из servers.json).
func (a *App) openLink(kind string) {
    a.mu.Lock()
    var url string
    if kind == "discord" {
        url = strings.TrimSpace(a.remote.Discord)
    } else {
        url = strings.TrimSpace(a.remote.Telegram)
    }
    a.mu.Unlock()
    name := "Discord"
    if kind != "discord" {
        name = "Telegram"
    }
    if url == "" {
        a.syncStatus("Ссылка на " + name + " появится позже.")
        return
    }
    if err := openURL(url); err == nil {
        a.syncStatus("Открываю " + name + "…")
    } else {
        a.syncStatus("Не удалось открыть ссылку: " + err.Error())
    }
}

// ---------------------------------------------------------------- вкладки

// applyTabUI — переключение страниц (UI-поток). Вкладки перекрашиваются
// в Paint (активная — с градиентной заливкой), поэтому их Invalidate.
func (a *App) applyTabUI(tab string) {
    a.activeTab = tab
    if a.pageNews == nil {
        return
    }
    a.pageNews.SetVisible(tab == "news")
    a.pageDl.SetVisible(tab == "dl")
    a.pageSrv.SetVisible(tab == "srv")
    for _, w := range []*walk.CustomWidget{a.tabNews, a.tabDl, a.tabSrv} {
        if w != nil {
            w.Invalidate()
        }
    }
}

func (a *App) switchTab(tab string) {
    a.mw.Synchronize(func() { a.applyTabUI(tab) })
}

// ---------------------------------------------------------------- карточки серверов

type cardRow struct {
    dotCol  walk.Color
    name    string
    chips   []string // статус / карта / пинг / IP (как чипы в референсе)
    players string
}

// serverAt возвращает сервер по индексу (с защитой от выхода за границы).
func (a *App) serverAt(idx int) (a2s.Server, bool) {
    a.mu.Lock()
    defer a.mu.Unlock()
    if idx < 0 || idx >= len(a.servers) {
        idx = 0
    }
    if idx >= len(a.servers) {
        return a2s.Server{}, false
    }
    return a.servers[idx], true
}

func (a *App) cardClicked(idx int) {
    now := time.Now()
    dbl := idx == a.lastClickIdx && now.Sub(a.lastClick) < 450*time.Millisecond
    a.lastClick, a.lastClickIdx = now, idx
    a.selIdx = idx
    a.applySelUI()
    if dbl {
        if srv, ok := a.serverAt(idx); ok {
            a.play(srv)
        }
    }
}

func (a *App) applySelUI() {
    for i := range a.cards {
        if a.cards[i].root != nil {
            a.cards[i].root.Invalidate() // рамка/подсветка выбранной — в Paint
        }
    }
}

// syncCards собирает строки карточек (в фоновом потоке) и рисует их в UI.
func (a *App) syncCards() {
    a.mu.Lock()
    rows := make([]cardRow, 0, len(a.servers))
    total, maxP := 0, 0
    for i := range a.servers {
        st, ok := a.state[i]
        ipChip := "IP " + a.servers[i].Host + ":" + strconv.Itoa(a.servers[i].Port)
        r := cardRow{dotCol: colTextDim, name: a.servers[i].Name, players: "—"}
        switch {
        case !ok:
            r.chips = []string{"проверка…", ipChip}
        case st.Online && st.Players >= 0:
            r.dotCol = colOk
            r.players = fmt.Sprintf("%d/%d", st.Players, st.Max)
            r.chips = []string{"● онлайн"}
            if st.Map != "" {
                r.chips = append(r.chips, st.Map)
            }
            if st.PingMs > 0 {
                r.chips = append(r.chips, fmt.Sprintf("%d мс", st.PingMs))
            }
            r.chips = append(r.chips, ipChip)
            total += st.Players
            if st.Max > 0 {
                maxP += st.Max
            }
        case st.Online:
            r.dotCol = colOk
            r.players = "?"
            r.chips = []string{"● онлайн", ipChip}
        default:
            r.dotCol = colBad
            r.chips = []string{"● не в сети", ipChip}
        }
        rows = append(rows, r)
    }
    a.mu.Unlock()
    a.mw.Synchronize(func() { a.applyCardsUI(rows, total, maxP) })
}

// applyCardsUI выполняется в UI-потоке: обновляет данные карточек и
// перерисовывает их (само рисование — в Paint из serverCard).
func (a *App) applyCardsUI(rows []cardRow, total, maxP int) {
    for i := range a.cards {
        c := &a.cards[i]
        if c.root == nil {
            continue
        }
        if i < len(rows) {
            c.shown = true
            c.name = rows[i].name
            c.chips = rows[i].chips
            c.players = rows[i].players
            c.dotCol = rows[i].dotCol
            c.root.SetVisible(a.filter == "" || strings.Contains(strings.ToLower(rows[i].name), a.filter))
        } else {
            c.shown = false
            c.root.SetVisible(false)
        }
        c.root.Invalidate()
    }
    if a.playersLbl != nil {
        a.playersLbl.SetText(fmt.Sprintf("в сети: %d/%d", total, maxP))
    }
}

// setFilter — поиск по имени сервера из шапки вкладки СЕРВЕРА (UI-поток).
func (a *App) setFilter(q string) {
    a.filter = strings.ToLower(strings.TrimSpace(q))
    for i := range a.cards {
        c := &a.cards[i]
        if c.root == nil {
            continue
        }
        c.root.SetVisible(c.shown && (a.filter == "" || strings.Contains(strings.ToLower(c.name), a.filter)))
    }
}

// ---------------------------------------------------------------- обновление списка

func (a *App) refreshServers() {
    a.mu.Lock()
    a.remote = loadConfig(a)
    remoteCfg := a.remote // снимок для работы вне блокировки
    a.servers = a.remote.Servers
    if len(a.servers) == 0 {
        a.servers = defaultServers
    }
    a.state = make(map[int]a2s.ServerInfo)
    // восстановить выбор последнего сервера
    sel := 0
    if a.settings.LastServer != "" {
        for i, s := range a.servers {
            if net.JoinHostPort(s.Host, strconv.Itoa(s.Port)) == a.settings.LastServer {
                sel = i
                break
            }
        }
    }
    a.selIdx = sel
    a.mu.Unlock()

    // новости: newsUrl из конфига -> из настроек -> вшитый GitHub
    newsURL := remoteCfg.NewsURL
    if newsURL == "" {
        newsURL = a.settings.NewsURL
    }
    if newsURL == "" {
        newsURL = defaultNewsURL
    }
    if items, ok := a2s.FetchNews(newsURL); ok {
        a.mu.Lock()
        a.newsItems = items
        a.mu.Unlock()
    }

    a.syncVersions()
    a.syncNews()
    a.syncCards()

    var wg sync.WaitGroup
    for i := range a.servers {
        wg.Add(1)
        go func(i int) {
            defer wg.Done()
            a.mu.Lock()
            srv := a.servers[i]
            a.mu.Unlock()

            info, err := a2s.QueryA2S(srv.Host, srv.Port, 3*time.Second)

            a.mu.Lock()
            if err == nil {
                a.state[i] = *info
            } else {
                a.state[i] = a2s.ServerInfo{Online: false}
            }
            a.mu.Unlock()
            a.syncCards()
        }(i)
    }
    wg.Wait()
}

// ---------------------------------------------------------------- новости/версии

// syncVersions — строки «установлена/актуальная» на вкладке ЗАГРУЗКИ плюс
// блок «доступна новая версия лаунчера» (launcherVersion из servers.json).
func (a *App) syncVersions() {
    a.mu.Lock()
    remote := a.remote.ClientVersion
    a.mu.Unlock()
    lURL, lVer := a.launcherUpdateAvailable()
    local := localVersion(a.settings.GameDir)
    upd := lURL != "" && lVer != ""
    a.mw.Synchronize(func() {
        if a.verLocal != nil {
            if local == "" {
                a.verLocal.SetText("Установленная версия: клиент не установлен")
            } else {
                a.verLocal.SetText("Установленная версия: " + local)
            }
        }
        if a.verRemote != nil {
            if remote == "" {
                a.verRemote.SetText("Актуальная версия: — (не задана в servers.json)")
            } else {
                a.verRemote.SetText("Актуальная версия: " + remote)
            }
        }
        if a.lblUpdate != nil {
            a.lblUpdate.SetVisible(remote != "" && local != remote)
        }
        if a.lblLauncherUpd != nil {
            if upd {
                a.lblLauncherUpd.SetText("Доступна новая версия ЛАУНЧЕРА (" + lVer + ") — жми «ОБНОВИТЬ ЛАУНЧЕР», лаунчер обновится сам.")
                a.lblLauncherUpd.SetVisible(true)
            } else {
                a.lblLauncherUpd.SetVisible(false)
            }
        }
        if a.launcherBtn != nil {
            a.launcherBtn.SetVisible(upd)
        }
        if a.updateBar != nil {
            // полоса внизу окна: видна всё время, пока есть апдейт — в том
            // числе после отказа («Нет») в стартовом диалоге обновления
            a.updateBar.SetVisible(upd)
        }
        // самообновление: один раз за сессию сразу предлагаем обновиться
        if upd && atomic.CompareAndSwapInt32(&a.updateAsked, 0, 1) {
            if walk.MsgBox(a.mw, "Обновление лаунчера",
                "Доступна новая версия лаунчера ("+lVer+").\nОбновить сейчас? Лаунчер сам скачает её и перезапустится.",
                walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) == walk.DlgCmdYes {
                go a.updateLauncher()
            }
        }
    })
}

// syncNews — текст вкладки НОВОСТИ (объявление + версия + справка).
func (a *App) syncNews() {
    a.mu.Lock()
    cfg := a.remote
    items := a.newsItems
    a.mu.Unlock()

    var b strings.Builder
    if cfg.ClientVersion != "" && localVersion(a.settings.GameDir) != cfg.ClientVersion {
        b.WriteString("ВАЖНО: доступна новая версия клиента (" + cfg.ClientVersion +
            "). Вкладка «ЗАГРУЗКИ» → «СКАЧАТЬ КЛИЕНТ».\n\n")
    }
    if lURL, lVer := a.launcherUpdateAvailable(); lURL != "" {
        b.WriteString("ВАЖНО: вышла новая версия ЛАУНЧЕРА (" + lVer +
            "). Вкладка «ЗАГРУЗКИ» → «ОБНОВИТЬ ЛАУНЧЕР» — он заменится сам.\n\n")
    }
    if len(items) > 0 {
        for _, n := range items {
            b.WriteString("■ ")
            if n.Date != "" {
                b.WriteString("[" + n.Date + "] ")
            }
            b.WriteString(n.Title + "\n")
            if n.Text != "" {
                b.WriteString(n.Text + "\n")
            }
            b.WriteString("\n")
        }
    } else if cfg.Notice != "" {
        b.WriteString(cfg.Notice + "\n\n")
    } else {
        b.WriteString("Новостей пока нет.\n\n")
    }
    b.WriteString("— подключение: вкладка «СЕРВЕРА», выбери сервер и жми ИГРАТЬ (нужен запущенный Steam и лицензия Rust);\n" +
        "— установка и обновление клиента: вкладка «ЗАГРУЗКИ»;\n" +
        "— наш Discord и Telegram — кнопки в левом меню;\n" +
        "— статус серверов обновляется раз в минуту, IP можно скопировать кнопкой «IP» на карточке.\n\n" +
        "Сборка лаунчера: " + launcherBuild)
    text := b.String()
    a.mw.Synchronize(func() {
        if a.newsEdit != nil {
            a.newsEdit.SetText(text)
        }
    })
}

// ---------------------------------------------------------------- обновление лаунчера

// launcherUpdateAvailable — есть ли обновление самого лаунчера: в servers.json
// заданы launcherUrl + launcherVersion, версия отличается от этой сборки и от
// той, которую мы уже успешно ставили (см. launcherSeenPath).
func (a *App) launcherUpdateAvailable() (url, want string) {
    a.mu.Lock()
    url, want = a.remote.LauncherURL, a.remote.LauncherVersion
    a.mu.Unlock()
    if url == "" || want == "" || want == launcherBuild {
        return "", ""
    }
    if seen := readLauncherSeen(); seen != "" && seen == want {
        return "", ""
    }
    return url, want
}

// downloadToFile — GET в файл с колбэком прогресса (для самообновления).
func downloadToFile(url, dst string, onProgress func(done, total int64)) error {
    resp, err := http.Get(url)
    if err != nil {
        return err
    }
    defer resp.Body.Close()
    if resp.StatusCode != http.StatusOK {
        return fmt.Errorf("HTTP %d", resp.StatusCode)
    }
    f, err := os.Create(dst)
    if err != nil {
        return err
    }
    defer f.Close()
    total := resp.ContentLength
    var done int64
    buf := make([]byte, 256*1024)
    for {
        n, err := resp.Body.Read(buf)
        if n > 0 {
            if _, werr := f.Write(buf[:n]); werr != nil {
                return werr
            }
            done += int64(n)
            if onProgress != nil && total > 0 && done/(8*1024*1024) != (done-int64(n))/(8*1024*1024) {
                onProgress(done, total) // каждые ~8 МБ
            }
        }
        if err == io.EOF {
            return nil
        }
        if err != nil {
            return err
        }
    }
}

// updateLauncher — самообновление без переустановки: качаем новый exe рядом
// с текущим, переименовываем запущенный файл (Windows это разрешает), кладём
// новый на его место и перезапускаемся. Если файл переименовать не удалось
// (нет прав) — новый exe кладётся рядом как Rust263Launcher_new.exe.
func (a *App) updateLauncher() {
    if !atomic.CompareAndSwapInt32(&a.busy, 0, 1) {
        a.syncStatus("Дождитесь завершения текущей загрузки.")
        return
    }
    defer atomic.StoreInt32(&a.busy, 0)

    url, want := a.launcherUpdateAvailable()
    if url == "" {
        a.syncStatus("Обновление не найдено — нажми «ОБНОВИТЬ» и попробуй снова.")
        return
    }
    // GitHub raw кэширует файлы в CDN до ~5 минут: после замены exe в репо
    // можно получить старый. Для raw-ссылок добавляем параметр-бастер —
    // CDN отдаёт свежий файл; другие хостинги не трогаем.
    if strings.Contains(url, "raw.githubusercontent.com") && !strings.Contains(url, "?") {
        url += fmt.Sprintf("?nocache=%d", time.Now().Unix())
    }
    exe, err := os.Executable()
    if err != nil {
        walk.MsgBox(a.mw, "Обновление лаунчера", "Не удалось определить путь exe: "+err.Error(), walk.MsgBoxIconError)
        return
    }
    dir := filepath.Dir(exe)
    tmp := filepath.Join(dir, "Rust263Launcher.update")

    progress := func(done, total int64) {
        a.syncStatus(fmt.Sprintf("Скачиваю обновление лаунчера: %d МБ / %d МБ", done/1024/1024, total/1024/1024))
    }
    a.syncStatus("Скачиваю обновление лаунчера…")
    derr := downloadToFile(url, tmp, progress)
    if derr != nil {
        // raw бывает недоступен у части провайдеров — вторая попытка через зеркало
        if m := a2s.MirrorURL(url); m != "" {
            a.syncStatus("Прямая ссылка не отвечает — пробую зеркало…")
            derr = downloadToFile(m, tmp, progress)
        }
    }
    if derr != nil {
        os.Remove(tmp)
        walk.MsgBox(a.mw, "Обновление лаунчера", "Не удалось скачать новый exe:\n"+derr.Error(), walk.MsgBoxIconError)
        return
    }
    if fi, ferr := os.Stat(tmp); ferr != nil || fi.Size() < 2*1024*1024 {
        os.Remove(tmp)
        walk.MsgBox(a.mw, "Обновление лаунчера",
            "Скачанный файл слишком мал — по ссылке не exe-файл.\nПроверь launcherUrl в servers.json.",
            walk.MsgBoxIconWarning)
        return
    }
    // PE-заголовок: файл обязан начинаться с «MZ» — защита от HTML-страниц
    // и битых загрузок, прошедших проверку размера.
    mf, merr := os.Open(tmp)
    if merr != nil {
        os.Remove(tmp)
        walk.MsgBox(a.mw, "Обновление лаунчера", "Не удалось открыть скачанный файл: "+merr.Error(), walk.MsgBoxIconError)
        return
    }
    magic := make([]byte, 2)
    _, mrerr := io.ReadFull(mf, magic)
    mf.Close()
    if mrerr != nil || string(magic) != "MZ" {
        os.Remove(tmp)
        walk.MsgBox(a.mw, "Обновление лаунчера",
            "Скачанный файл не является exe (нет MZ-заголовка).\nПроверь launcherUrl в servers.json.",
            walk.MsgBoxIconWarning)
        return
    }
    old := filepath.Join(dir, "Rust263Launcher_old.exe")
    _ = os.Remove(old)
    if rerr := os.Rename(exe, old); rerr != nil {
        // текущий файл не переименовался (права/антивирус) — кладём новый рядом
        final := filepath.Join(dir, "Rust263Launcher_new.exe")
        _ = os.Remove(final)
        if err2 := os.Rename(tmp, final); err2 == nil {
            writeLauncherSeen(want)
            walk.MsgBox(a.mw, "Обновление скачано",
                "Новая версия ("+want+") лежит рядом:\n"+final+"\n\nЗапусти её — старый файл можно удалить.",
                walk.MsgBoxIconInformation)
            return
        }
        walk.MsgBox(a.mw, "Обновление лаунчера", "Не удалось записать новый exe: "+rerr.Error(), walk.MsgBoxIconError)
        return
    }
    if rerr := os.Rename(tmp, exe); rerr != nil {
        _ = os.Rename(old, exe) // откат: возвращаем рабочий файл на место
        walk.MsgBox(a.mw, "Обновление лаунчера", "Не удалось подменить exe: "+rerr.Error(), walk.MsgBoxIconError)
        return
    }
    a.syncStatus("Обновление готово, перезапускаюсь…")
    writeLauncherSeen(want)
    cmd := exec.Command(exe)
    cmd.Dir = dir
    if serr := cmd.Start(); serr != nil {
        walk.MsgBox(a.mw, "Обновление готово",
            "Новая версия ("+want+") скачана:\n"+exe+"\n\nЗапусти её вручную.", walk.MsgBoxIconInformation)
        return
    }
    os.Exit(0) // новый экземпляр уже стартовал — этот закрывается
}

// ---------------------------------------------------------------- настройки

// ---------------------------------------------------------------- выбор папки

var (
    dllShell32               = windows.NewLazySystemDLL("shell32.dll")
    procSHBrowseForFolderW   = dllShell32.NewProc("SHBrowseForFolderW")
    procSHGetPathFromIDListW = dllShell32.NewProc("SHGetPathFromIDListW")
)

// browseInfoW — BROWSEINFOW из shell32 (в lxn/win его нет): параметры
// системного диалога выбора папки.
type browseInfoW struct {
    hwndOwner      uintptr
    pidlRoot       uintptr
    pszDisplayName *uint16 // буфер под отображаемое имя папки
    lpszTitle      *uint16
    ulFlags        uint32
    lpfn           uintptr // колбэк (не нужен)
    lParam         uintptr
    iImage         int32
}

// browseFolder — системный «Обзор папок» (как в установщиках): дерево папок
// с кнопкой «Создать папку». Возвращает путь и флаг «не Отмена».
func browseFolder(owner win.HWND, title string) (string, bool) {
    titlePtr, err := windows.UTF16PtrFromString(title)
    if err != nil {
        return "", false
    }
    disp := make([]uint16, 2048)
    bi := browseInfoW{
        hwndOwner:      uintptr(owner),
        pszDisplayName: &disp[0],
        lpszTitle:      titlePtr,
        // BIF_RETURNONLYFSDIRS | BIF_EDITBOX | BIF_NEWDIALOGSTYLE
        ulFlags: 0x0001 | 0x0010 | 0x0040,
    }
    pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
    if pidl == 0 {
        return "", false // пользователь нажал Отмена
    }
    defer win.CoTaskMemFree(pidl)
    pathPtr, _, _ := procSHGetPathFromIDListW.Call(pidl)
    if pathPtr == 0 {
        return "", false
    }
    // uintptr из syscall.Call → *uint16 — санкционированный паттерн для
    // результатов syscall; go vet -unsafeptr ругается ложно (поэтому vet в
    // этом проекте запускается с -unsafeptr=false)
    return windows.UTF16PtrToString((*uint16)(unsafe.Pointer(pathPtr))), true
}

// ---------------------------------------------------------------- настройки

func (a *App) openSettings() {
    var dlg *walk.Dialog
    var leDir *walk.LineEdit

    _, runErr := (dec.Dialog{
        AssignTo:   &dlg,
        Title:      "Настройки",
        Background: dB(colSide),
        MinSize:    dec.Size{Width: 560, Height: 240},
        Layout:     dec.VBox{},
        Children: []dec.Widget{
            dec.Label{Text: "Папка игры (куда распаковать клиент):", TextColor: colText},
            dec.Composite{
                Layout: dec.HBox{MarginsZero: true, Spacing: 6},
                Children: []dec.Widget{
                    dec.LineEdit{AssignTo: &leDir, Text: a.settings.GameDir, CueBanner: `C:\Rust263`, ReadOnly: true},
                    dec.PushButton{Text: "Обзор…", MinSize: dec.Size{Width: 90}, OnClicked: func() {
                        if p, ok := browseFolder(dlg.Handle(), "Выбери папку для установки клиента"); ok && p != "" {
                            leDir.SetText(p)
                        }
                    }},
                },
            },
            dec.VSpacer{Size: 4},
            dec.Label{Text: "Ссылки на клиент, список серверов и новости зашиты в лаунчер", TextColor: colTextDim, Font: fontSubtitle},
            dec.Label{Text: "и меняются только в репозитории (servers.json) — здесь их менять нельзя.", TextColor: colTextDim, Font: fontSubtitle},
            dec.VSpacer{StretchFactor: 1},
            dec.Composite{
                Layout: dec.HBox{},
                Children: []dec.Widget{
                    dec.PushButton{Text: "Сохранить", OnClicked: func() {
                        if p := strings.TrimSpace(leDir.Text()); p != "" {
                            a.settings.GameDir = p
                        }
                        if err := saveSettings(a.settings); err != nil {
                            walk.MsgBox(dlg, "Ошибка", "Не удалось сохранить настройки: "+err.Error(), walk.MsgBoxIconError)
                            return
                        }
                        dlg.Accept()
                    }},
                    dec.HSpacer{},
                    dec.PushButton{Text: "Отмена", OnClicked: func() { dlg.Cancel() }},
                },
            },
        },
    }).Run(a.mw)
    if runErr != nil {
        return
    }
    go a.refreshServers()
}

// ---------------------------------------------------------------- скачивание

var errCancelled = errors.New("загрузка отменена")

func humanGB(b float64) string {
    return fmt.Sprintf("%.1f ГБ", b/1024/1024/1024)
}

func (a *App) startDownload() {
    if !atomic.CompareAndSwapInt32(&a.busy, 0, 1) {
        return
    }
    defer atomic.StoreInt32(&a.busy, 0)

    url := a.effectiveDownloadURL()
    version := a.effectiveVersion()
    if url == "" {
        walk.MsgBox(a.mw, "Нет ссылки", "Ссылка на архив клиента не задана (downloadUrl в servers.json).", walk.MsgBoxIconWarning)
        return
    }
    dir := a.settings.GameDir
    if dir == "" {
        dir = `C:\Rust263`
    }
    // прикинуть размер архива для текста вопроса (не удалось — не критично);
    // gofile отдаёт размер только с авторизацией гостя
    sizeNote := "размер уточнится при скачивании"
    if req, err := http.NewRequest("HEAD", url, nil); err == nil {
        if strings.Contains(url, "gofile.io") {
            if tok := gofileGuestToken(); tok != "" {
                req.Header.Set("Authorization", "Bearer "+tok)
            }
        }
        if resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req); err == nil {
            if resp.Body != nil {
                resp.Body.Close()
            }
            if resp.ContentLength > 0 {
                sizeNote = "размер архива: " + humanGB(float64(resp.ContentLength))
            }
        }
    }
    r := walk.MsgBox(a.mw, "Скачать клиент",
        fmt.Sprintf("Будет скачан архив клиента Rust 263 (%s) и распакован в:\n%s\n\n"+
            "Нужно свободное место на архив и распаковку — архив удалится сам.\n"+
            "Требуется Steam и лицензия Rust.\n\nНачать?", sizeNote, dir),
        walk.MsgBoxYesNo|walk.MsgBoxIconQuestion)
    if r != walk.DlgCmdYes {
        return
    }

    a.cancelDL.Store(false)
    a.setButtons(false)
    go a.downloadWorker(url, dir, version)
}

func (a *App) downloadWorker(url, dir, version string) {
    defer a.setButtons(true)
    a.syncStatus("Подготовка...")

    // страница gofile (…/d/ID) → прямая ссылка на файл (best-effort: у
    // гостевого API бывает лимит error-notPremium — тогда качаем как есть)
    if direct, name, ok := resolveGofilePage(url); ok {
        if isSplitRar(name) {
            a.syncStatus("gofile: составной архив не поддерживается")
            walk.MsgBox(a.mw, "Скачивание клиента",
                "Архив на gofile разбит на части ("+name+").\nЛаунчер умеет цельные .zip и .rar — загрузи клиент одним файлом\nи укажи в servers.json прямую ссылку (downloadUrl).",
                walk.MsgBoxIconWarning)
            return
        }
        url = direct
    }
    // gofile требует авторизацию даже для прямых ссылок — нужен гостевой токен
    authToken := ""
    if strings.Contains(url, "gofile.io") {
        a.syncStatus("Авторизация на gofile…")
        authToken = gofileGuestToken()
    }

    _ = os.MkdirAll(dir, 0o755)
    archivePath := filepath.Join(filepath.Dir(dir), "Rust263_client.download")
    partPath := archivePath + ".part"

    // --- фаза 1: скачивание с докачкой и возможностью отмены
    if err := downloadFile(url, archivePath, partPath, a, authToken); err != nil {
        if errors.Is(err, errCancelled) {
            a.syncStatus("Загрузка отменена. Прогресс сохранён — продолжится при следующем скачивании.")
            return
        }
        a.syncStatus("Ошибка скачивания: " + err.Error())
        walk.MsgBox(a.mw, "Ошибка скачивания", err.Error(), walk.MsgBoxIconError)
        return
    }

    // --- фаза 2: распаковка
    a.mw.Synchronize(func() {
        if a.cancelBtn != nil {
            a.cancelBtn.SetVisible(false)
        }
    })
    // zip или rar решаем по сигнатуре файла, а не по расширению ссылки
    kind, kerr := sniffArchive(archivePath)
    if kerr != nil {
        os.Remove(archivePath)
        a.syncStatus("Ошибка: " + kerr.Error())
        walk.MsgBox(a.mw, "Ошибка скачивания",
            kerr.Error()+"\n\nЕсли в servers.json указана страница gofile (…/d/ID) —\nзамени её прямой ссылкой на файл (downloadUrl).",
            walk.MsgBoxIconError)
        return
    }
    a.syncStatus("Распаковка (это долго, не закрывайте окно)...")
    a.syncProgress(0)
    if kind == "zip" {
        if err := extractZip(archivePath, dir, a); err != nil {
            a.syncStatus("Ошибка распаковки: " + err.Error())
            walk.MsgBox(a.mw, "Ошибка распаковки", err.Error(), walk.MsgBoxIconError)
            return
        }
    } else {
        if err := extractRar(archivePath, dir, a); err != nil {
            a.syncStatus("Ошибка распаковки: " + err.Error())
            walk.MsgBox(a.mw, "Ошибка распаковки", err.Error(), walk.MsgBoxIconError)
            return
        }
    }

    // архив удаляется сам — место под него не остаётся
    _ = os.Remove(archivePath)
    _ = os.WriteFile(versionFilePath(dir), []byte(version), 0o644)
    a.syncProgress(0)
    a.syncStatus("Готово! Вкладка «СЕРВЕРА» → «ИГРАТЬ».")
    msg := "Клиент установлен в\n" + dir
    if version != "" {
        msg += "\nВерсия: " + version
    }
    msg += "\n\nНапоминаем: для игры нужен запущенный Steam и лицензия Rust."
    walk.MsgBox(a.mw, "Готово", msg, walk.MsgBoxIconInformation)
    go a.refreshServers() // обновить версии и новости
}

func downloadFile(url, archivePath, partPath string, a *App, authToken string) error {
    var existing int64
    if st, err := os.Stat(partPath); err == nil {
        existing = st.Size()
        a.syncStatus(fmt.Sprintf("Продолжаю скачивание с %s...", humanGB(float64(existing))))
    }

    client := &http.Client{Timeout: 0}
    var resp *http.Response
    var err error
    for attempt := 0; attempt < 5; attempt++ {
        if a.cancelDL.Load() {
            return errCancelled
        }
        req, rerr := http.NewRequest("GET", url, nil)
        if rerr != nil {
            return rerr
        }
        if existing > 0 {
            req.Header.Set("Range", "bytes="+strconv.FormatInt(existing, 10)+"-")
        }
        if authToken != "" && strings.Contains(url, "gofile.io") {
            req.Header.Set("Authorization", "Bearer "+authToken)
        }
        resp, err = client.Do(req)
        if err == nil && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent) {
            break
        }
        if resp != nil {
            resp.Body.Close()
        }
        time.Sleep(2 * time.Second)
    }
    if err != nil {
        return fmt.Errorf("нет связи с сервером: %v", err)
    }
    defer resp.Body.Close()

    flags := os.O_CREATE | os.O_WRONLY
    if resp.StatusCode == http.StatusPartialContent && existing > 0 {
        flags |= os.O_APPEND
    } else {
        existing = 0 // сервер не поддержал докачку — качаем заново
    }
    f, err := os.OpenFile(partPath, flags, 0o644)
    if err != nil {
        return err
    }
    defer f.Close()

    total := existing + resp.ContentLength
    buf := make([]byte, 8*1024*1024)
    written := existing
    lastUI := time.Now()
    for {
        if a.cancelDL.Load() {
            return errCancelled // .part сохраняется — докачка продолжится позже
        }
        nr, rerr := resp.Body.Read(buf)
        if nr > 0 {
            if _, werr := f.Write(buf[:nr]); werr != nil {
                return werr
            }
            written += int64(nr)
            if total > 0 && time.Since(lastUI) > 500*time.Millisecond {
                lastUI = time.Now()
                pct := int(100 * written / total)
                a.syncProgress(pct)
                a.syncStatus(fmt.Sprintf("Скачивание: %s из %s (%d%%)", humanGB(float64(written)), humanGB(float64(total)), pct))
            }
        }
        if rerr == io.EOF {
            break
        }
        if rerr != nil {
            return rerr
        }
    }
    a.syncStatus("Скачивание завершено: " + humanGB(float64(written)))
    return os.Rename(partPath, archivePath)
}

func extractZip(zipPath, dest string, a *App) error {
    r, err := zip.OpenReader(zipPath)
    if err != nil {
        return fmt.Errorf("архив не читается: %v", err)
    }
    defer r.Close()

    // определяем корневую папку архива (если весь контент лежит в одной папке)
    counts := map[string]int{}
    files := 0
    for _, f := range r.File {
        name := strings.ReplaceAll(f.Name, "\\", "/")
        if strings.HasSuffix(name, "/") {
            continue
        }
        files++
        parts := strings.SplitN(name, "/", 2)
        if len(parts) == 2 {
            counts[parts[0]]++
        }
    }
    root := ""
    if len(counts) == 1 {
        for k := range counts {
            root = k + "/"
        }
    }

    destClean := filepath.Clean(dest)
    done := 0
    lastUI := time.Now()
    for _, f := range r.File {
        name := strings.ReplaceAll(f.Name, "\\", "/")
        if root != "" && strings.HasPrefix(name, root) {
            name = strings.TrimPrefix(name, root)
        }
        if name == "" || strings.HasSuffix(name, "/") {
            continue
        }
        target := filepath.Join(destClean, filepath.FromSlash(name))
        if !strings.HasPrefix(target, destClean+string(os.PathSeparator)) {
            return fmt.Errorf("опасный путь в архиве: %s", f.Name)
        }
        if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
            return err
        }
        rc, err := f.Open()
        if err != nil {
            return err
        }
        out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
        if err != nil {
            rc.Close()
            return err
        }
        _, err = io.CopyBuffer(out, rc, make([]byte, 8*1024*1024))
        out.Close()
        rc.Close()
        if err != nil {
            return err
        }
        done++
        if files > 0 && time.Since(lastUI) > 500*time.Millisecond {
            lastUI = time.Now()
            pct := int(100 * done / files)
            a.syncProgress(pct)
            a.syncStatus(fmt.Sprintf("Распаковка: %d из %d файлов (%d%%)", done, files, pct))
        }
    }
    return nil
}

// gofileGuestToken — гостевой аккаунт gofile: прямые ссылки на файлы
// (store-….gofile.io/download/web/…) отдают содержимое только с заголовком
// Authorization: Bearer <токен>. Токен кэшируется на время сессии.
func gofileGuestToken() string {
    gofileTokMu.Lock()
    defer gofileTokMu.Unlock()
    if gofileTok != "" {
        return gofileTok
    }
    client := &http.Client{Timeout: 20 * time.Second}
    resp, err := client.Post("https://api.gofile.io/accounts", "application/json", nil)
    if err != nil {
        return ""
    }
    defer resp.Body.Close()
    var acc struct {
        Status string `json:"status"`
        Data   struct {
            Token string `json:"token"`
        } `json:"data"`
    }
    b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
    if json.Unmarshal(b, &acc) != nil || acc.Status != "ok" || acc.Data.Token == "" {
        return ""
    }
    gofileTok = acc.Data.Token
    return gofileTok
}

var (
    gofileTokMu sync.Mutex
    gofileTok   string
)

// resolveGofilePage — если url это СТРАНИЦА gofile (…/d/ID), а не прямой
// файл, пробуем получить прямую ссылку через API (гостевой аккаунт). У
// гостевых аккаунтов бывает лимит error-notPremium — тогда возвращаем
// ok=false и качаем ссылку как есть.
func resolveGofilePage(pageURL string) (direct, fileName string, ok bool) {
    u, err := url.Parse(pageURL)
    if err != nil || !strings.Contains(strings.ToLower(u.Host), "gofile.io") ||
        !strings.HasPrefix(u.Path, "/d/") {
        return "", "", false // не страница gofile — это уже прямая ссылка
    }
    id := strings.TrimPrefix(u.Path, "/d/")
    if i := strings.IndexByte(id, '/'); i >= 0 {
        id = id[:i]
    }
    if id == "" {
        return "", "", false
    }
    tok := gofileGuestToken()
    if tok == "" {
        return "", "", false
    }
    client := &http.Client{Timeout: 20 * time.Second}
    req, _ := http.NewRequest("GET",
        "https://api.gofile.io/contents/"+url.PathEscape(id)+"?page=1&pageSize=100", nil)
    req.Header.Set("Authorization", "Bearer "+tok)
    resp, err := client.Do(req)
    if err != nil {
        return "", "", false
    }
    defer resp.Body.Close()
    var body struct {
        Status string `json:"status"`
        Data   struct {
            Type string `json:"type"`
            Link string `json:"link"`
            Name string `json:"name"`
            Children map[string]struct {
                Name string `json:"name"`
                Type string `json:"type"`
                Link string `json:"link"`
                Size int64  `json:"size"`
            } `json:"children"`
        } `json:"data"`
    }
    b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
    if json.Unmarshal(b, &body) != nil || body.Status != "ok" {
        return "", "", false
    }
    if body.Data.Type == "file" && body.Data.Link != "" {
        return body.Data.Link, body.Data.Name, true
    }
    if len(body.Data.Children) == 1 {
        for _, c := range body.Data.Children {
            if c.Type == "file" && c.Link != "" {
                return c.Link, c.Name, true
            }
        }
    }
    return "", "", false
}

// isSplitRar — составной архив (…partNN.rar): rardecode не умеет склеивать тома.
func isSplitRar(name string) bool {
    n := strings.ToLower(name)
    return strings.HasSuffix(n, ".rar") && strings.Contains(n, ".part")
}

// sniffArchive — тип архива по сигнатуре: «PK…» — zip, «Rar!» — rar.
func sniffArchive(path string) (string, error) {
    f, err := os.Open(path)
    if err != nil {
        return "", err
    }
    defer f.Close()
    magic := make([]byte, 8)
    if _, err := io.ReadFull(f, magic); err != nil && err != io.ErrUnexpectedEOF {
        return "", err
    }
    switch {
    case bytes.HasPrefix(magic, []byte("PK\x03\x04")):
        return "zip", nil
    case bytes.HasPrefix(magic, []byte("Rar!\x1a\x07")):
        return "rar", nil
    }
    return "", errors.New("файл не является zip- или rar-архивом (сервер отдал HTML-страницу?)")
}

// extractRar — распаковка RAR (форматы 4 и 5) через rardecode. Прогресс — по
// распакованным байтам: общего размера в заголовках rar нет, поэтому до
// конца процент оценивается по размеру самого архива (×1.5). Составные
// .partN.rar не поддерживаются — только цельный архив.
func extractRar(archivePath, dest string, a *App) error {
    rc, err := rardecode.OpenReader(archivePath)
    if err != nil {
        return fmt.Errorf("rar-архив не читается: %v (составной .partN.rar не поддерживается — нужен цельный архив)", err)
    }
    defer rc.Close()

    estTotal := int64(1)
    if fi, err := os.Stat(archivePath); err == nil && fi.Size() > 0 {
        estTotal = fi.Size() * 3 / 2
    }
    destClean := filepath.Clean(dest)
    var unpacked int64
    lastUI := time.Now()
    for {
        h, err := rc.Next()
        if err == io.EOF {
            break
        }
        if err != nil {
            return err
        }
        name := strings.ReplaceAll(h.Name, "\\", "/")
        if name == "" {
            continue
        }
        target := filepath.Join(destClean, filepath.FromSlash(name))
        if !strings.HasPrefix(target, destClean+string(os.PathSeparator)) {
            return fmt.Errorf("опасный путь в архиве: %s", h.Name)
        }
        if h.IsDir {
            if err := os.MkdirAll(target, 0o755); err != nil {
                return err
            }
            continue
        }
        if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
            return err
        }
        out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
        if err != nil {
            return err
        }
        n, cerr := io.CopyBuffer(out, rc, make([]byte, 8*1024*1024))
        out.Close()
        if cerr != nil {
            return cerr
        }
        unpacked += n
        if time.Since(lastUI) > 500*time.Millisecond {
            lastUI = time.Now()
            pct := int(100 * unpacked / estTotal)
            if pct > 95 {
                pct = 95 // оценка грубая: последние проценты — по завершении
            }
            a.syncProgress(pct)
            a.syncStatus(fmt.Sprintf("Распаковка: %s (%d%%)", filepath.Base(name), pct))
        }
    }
    a.syncProgress(100)
    return nil
}

// ---------------------------------------------------------------- потокобезопасный UI

func (a *App) syncStatus(s string) {
    a.mw.Synchronize(func() { a.status.SetText(s) })
}

// syncProgress обновляет процент и перерисовывает прогресс-бар
// (колея и градиентная заливка рисуются в Paint, см. progressPaint).
func (a *App) syncProgress(p int) {
    atomic.StoreInt32(&a.lastPct, int32(p))
    a.mw.Synchronize(func() {
        if a.pb != nil {
            a.pb.Invalidate()
        }
    })
}

func (a *App) setButtons(on bool) {
    a.mw.Synchronize(func() {
        for _, w := range []*walk.CustomWidget{a.playBtn, a.dlBtn} {
            if w != nil {
                w.SetEnabled(on)
                w.Invalidate()
            }
        }
        if a.cancelBtn != nil {
            a.cancelBtn.SetVisible(!on)
        }
        if !on {
            a.applyTabUI("dl") // во время скачивания показать вкладку ЗАГРУЗКИ
        }
    })
}

// ---------------------------------------------------------------- UI-конструкторы

// paintFramed — Paint обычной кнопки: PNG-фрейм (чёрный скруглённый
// прямоугольник с тонкой красно-оранжевой градиентной обводкой) растягивается
// на всю кнопку, поверх — иконка слева и надпись. У неактивной кнопки текст
// тусклее.
func paintFramed(cwRef **walk.CustomWidget, icon *walk.Bitmap, text string, f *walk.Font, fg, fgOff walk.Color) walk.PaintFunc {
    return func(canvas *walk.Canvas, bounds walk.Rectangle) error {
        clearPaint(canvas, cwRef, brushContent, bounds)
        txtCol := fg
        if cwRef != nil && *cwRef != nil && !(*cwRef).Enabled() {
            txtCol = fgOff
        }
        if frame := frames["btn"]; frame != nil {
            if err := canvas.DrawImageStretchedPixels(frame, bounds); err != nil {
                return err
            }
        }
        h := bounds.Height
        if icon != nil {
            _ = canvas.DrawImagePixels(icon, walk.Point{X: bounds.X + 14, Y: bounds.Y + (h-14)/2})
            return canvas.DrawTextPixels(text, f, txtCol, walk.Rectangle{
                X: bounds.X + 42, Y: bounds.Y, Width: bounds.Width - 52, Height: h,
            }, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine)
        }
        return canvas.DrawTextPixels(text, f, txtCol, bounds, walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
    }
}

// framedBtn — чёрная скруглённая кнопка с градиентной обводкой; width>0
// фиксирует и ширину (иначе VBox растягивает кнопку на всю ширину страницы).
func framedBtn(assignTo **walk.CustomWidget, parent walk.Color, icon *walk.Bitmap, text string, f *walk.Font, fg, fgOff walk.Color, height, width, stretch int, visible bool, onClick func(x, y int, b walk.MouseButton)) dec.CustomWidget {
    handler := func(x, y int, b walk.MouseButton) {
        if b == walk.LeftButton && onClick != nil {
            onClick(x, y, b)
        }
    }
    return dec.CustomWidget{
        AssignTo:            assignTo,
        Background:          dB(parent),
        Visible:             visible,
        MinSize:             dec.Size{Width: width, Height: height},
        MaxSize:             dec.Size{Width: width, Height: height}, // фикс размеров: sf=0 walk считает за 1 и растягивает кнопку
        StretchFactor:       stretch,
        InvalidatesOnResize: true,
        PaintMode:           dec.PaintBuffered,
        PaintPixels:         paintFramed(assignTo, icon, text, f, fg, fgOff),
        OnMouseDown:         handler,
    }
}

// menuBtn — пункт левого меню (как в референсе): иконка + подпись; выбранный
// пункт получает тёмно-оранжевую скруглённую подложку и оранжевый текст.
// Для пунктов без состояния (Discord и т.п.) передаётся key="".
func menuBtn(a *App, assignTo **walk.CustomWidget, key, text string, icon *walk.Bitmap, onClick func(x, y int, b walk.MouseButton)) dec.CustomWidget {
    handler := func(x, y int, b walk.MouseButton) {
        if b == walk.LeftButton && onClick != nil {
            onClick(x, y, b)
        }
    }
    paint := func(canvas *walk.Canvas, bounds walk.Rectangle) error {
        clearPaint(canvas, assignTo, brushSide, bounds)
        active := key != "" && a.activeTab == key
        if active {
            _ = canvas.FillRoundedRectanglePixels(brushMenuSel, walk.Rectangle{
                X: bounds.X, Y: bounds.Y + 2, Width: bounds.Width, Height: bounds.Height - 4,
            }, walk.Size{Width: 9, Height: 9})
        }
        txtCol := walk.RGB(0xC9, 0xC4, 0xBE)
        if active {
            txtCol = colAccentHi
        }
        if icon != nil {
            _ = canvas.DrawImagePixels(icon, walk.Point{X: bounds.X + 12, Y: bounds.Y + (bounds.Height-16)/2})
        }
        return canvas.DrawTextPixels(text, wfMenu, txtCol, walk.Rectangle{
            X: bounds.X + 40, Y: bounds.Y, Width: bounds.Width - 48, Height: bounds.Height,
        }, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine)
    }
    return dec.CustomWidget{
        AssignTo:            assignTo,
        Background:          dB(colSide),
        MinSize:             dec.Size{Height: 32},
        MaxSize:             dec.Size{Height: 32}, // фикс высоты пункта меню
        InvalidatesOnResize: true,
        PaintMode:           dec.PaintBuffered,
        PaintPixels:         paint,
        OnMouseDown:         handler,
    }
}

// playBarPaint — нижняя полоса ИГРАТЬ: градиентная заливка (как кнопка
// «Играть» в референсе), по центру надпись.
func playBarPaint(cwRef **walk.CustomWidget) walk.PaintFunc {
    return func(canvas *walk.Canvas, bounds walk.Rectangle) error {
        clearPaint(canvas, cwRef, brushContent, bounds)
        if frame := frames["play"]; frame != nil {
            if err := canvas.DrawImageStretchedPixels(frame, bounds); err != nil {
                return err
            }
        }
        txtCol := colWhite
        if cwRef != nil && *cwRef != nil && !(*cwRef).Enabled() {
            txtCol = colTextDim
        }
        return canvas.DrawTextPixels("ИГРАТЬ", wfBig, txtCol, bounds, walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
    }
}

// updateBarPaint — полоса «доступно обновление»: градиентный оранжевый фрейм
// play.png, тёмная надпись по центру; клик по полосе запускает самообновление.
func updateBarPaint(cwRef **walk.CustomWidget) walk.PaintFunc {
    return func(canvas *walk.Canvas, bounds walk.Rectangle) error {
        clearPaint(canvas, cwRef, brushContent, bounds)
        if frame := frames["play"]; frame != nil {
            if err := canvas.DrawImageStretchedPixels(frame, bounds); err != nil {
                return err
            }
        }
        return canvas.DrawTextPixels("ДОСТУПНА НОВАЯ ВЕРСИЯ ЛАУНЧЕРА — НАЖМИТЕ, ЧТОБЫ ОБНОВИТЬСЯ", wfBold, colOnYellow, bounds,
            walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
    }
}

// playBarBtn — нижняя градиентная кнопка ИГРАТЬ.
func playBarBtn(assignTo **walk.CustomWidget, onClick func(x, y int, b walk.MouseButton)) dec.CustomWidget {
    handler := func(x, y int, b walk.MouseButton) {
        if b == walk.LeftButton && onClick != nil {
            onClick(x, y, b)
        }
    }
    return dec.CustomWidget{
        AssignTo:            assignTo,
        Background:          dB(colContent),
        MinSize:             dec.Size{Height: 56},
        MaxSize:             dec.Size{Height: 56}, // фикс высоты ИГРАТЬ
        InvalidatesOnResize: true,
        PaintMode:           dec.PaintBuffered,
        PaintPixels:         playBarPaint(assignTo),
        OnMouseDown:         handler,
    }
}

// chipW — оценка ширины чипа по тексту (TextSize в walk нет; одна и та же
// оценка используется в Paint и в обработчике клика, поэтому клик по IP-чипу
// работает точно).
func chipW(s string) int {
    w := 18
    for _, r := range s {
        switch {
        case r == ' ':
            w += 4
        case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z',
            r == '.', r == ':', r == '-':
            w += 6
        case r >= 'А' && r <= 'я', r == 'Ё', r == 'ё', r == '…', r == '●':
            w += 8
        default:
            w += 7
        }
    }
    return w
}

// serverCard — карточка сервера как в референсе: сверху имя и пилюля игроков
// (у выбранной пилюля оранжевая), ниже ряд чипов (статус / карта / пинг / IP).
// Клик по карточке выбирает её, двойной — играет; клик по IP-чипу копирует адрес.
func serverCard(a *App, i int) dec.CustomWidget {
    c := &a.cards[i]
    onMouse := func(x, y int, b walk.MouseButton) {
        if b != walk.LeftButton || c.root == nil {
            return
        }
        if y > c.root.Height()/2 { // нижний ряд — чипы
            x0 := 18
            for j, txt := range c.chips {
                cw := chipW(txt)
                if x >= x0 && x <= x0+cw && j == len(c.chips)-1 && strings.HasPrefix(txt, "IP ") {
                    a.copyIP(i)
                    return
                }
                x0 += cw + 8
            }
        }
        a.cardClicked(i)
    }
    paint := func(canvas *walk.Canvas, bounds walk.Rectangle) error {
        clearPaint(canvas, &c.root, brushContent, bounds)
        sel := i == a.selIdx
        frame := frames["card"]
        if sel {
            frame = frames["card_sel"]
        }
        if frame != nil {
            if err := canvas.DrawImageStretchedPixels(frame, bounds); err != nil {
                return err
            }
        }
        w, h := bounds.Width, bounds.Height
        // строка 1: имя + пилюля игроков справа; выбранная карточка залита
        // жёлтым (фрейм card_sel) — текст и пилюля становятся тёмными
        nameCol, pillFill, pillTx := colWhite, brushPill, colText
        if sel {
            nameCol, pillFill, pillTx = colOnYellow, brushChip, colWhite
        }
        _ = canvas.DrawTextPixels(c.name, wfName, nameCol, walk.Rectangle{
            X: bounds.X + 18, Y: bounds.Y + 4, Width: w - 140, Height: h/2 - 4,
        }, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine)
        pill := walk.Rectangle{X: bounds.X + w - 100, Y: bounds.Y + 8, Width: 84, Height: 22}
        _ = canvas.FillRoundedRectanglePixels(pillFill, pill, walk.Size{Width: 11, Height: 11})
        _ = canvas.DrawTextPixels(c.players, wfPill, pillTx, pill,
            walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
        // строка 2: чипы; последний с префиксом "IP " кликабелен
        x0 := bounds.X + 18
        for _, txt := range c.chips {
            cw := chipW(txt)
            if x0+cw > bounds.X+w-14 {
                break
            }
            chip := walk.Rectangle{X: x0, Y: bounds.Y + h/2 + 3, Width: cw, Height: h/2 - 9}
            _ = canvas.FillRoundedRectanglePixels(brushChip, chip, walk.Size{Width: 9, Height: 9})
            txCol := colText
            switch {
            case strings.HasPrefix(txt, "IP "):
                txCol = walk.RGB(0xE8, 0x7A, 0x3A)
            case strings.HasPrefix(txt, "●"):
                txCol = c.dotCol
            case txt == "проверка…":
                txCol = colTextDim
            }
            _ = canvas.DrawTextPixels(txt, wfChip, txCol, chip,
                walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
            x0 += cw + 8
        }
        return nil
    }
    return dec.CustomWidget{
        AssignTo:            &a.cards[i].root,
        Background:          dB(colContent),
        Visible:             false,
        MinSize:             dec.Size{Height: 64},
        MaxSize:             dec.Size{Height: 64}, // фикс высоты карточки (иначе растягивается на весь список)
        InvalidatesOnResize: true,
        PaintMode:           dec.PaintBuffered,
        PaintPixels:         paint,
        OnMouseDown:         onMouse,
    }
}

// progressPaint — тёмная колея и градиентная заливка прогресса по проценту.
func progressPaint(a *App) walk.PaintFunc {
    return func(canvas *walk.Canvas, bounds walk.Rectangle) error {
        clearPaint(canvas, &a.pb, brushContent, bounds)
        if tr := frames["track"]; tr != nil {
            if err := canvas.DrawImageStretchedPixels(tr, bounds); err != nil {
                return err
            }
        }
        pct := int(atomic.LoadInt32(&a.lastPct))
        if pct > 0 {
            fw := bounds.Width * pct / 100
            if fw < 26 {
                fw = 26
            }
            if fw > bounds.Width {
                fw = bounds.Width
            }
            if ff := frames["fill"]; ff != nil {
                _ = canvas.DrawImageStretchedPixels(ff, walk.Rectangle{
                    X: bounds.X, Y: bounds.Y, Width: fw, Height: bounds.Height,
                })
            }
        }
        return nil
    }
}

// ---------------------------------------------------------------- главный цикл

func main() {
    app := &App{settings: loadSettings(), state: map[int]a2s.ServerInfo{}}
    icons := loadIcons()
    loadFrames()
    initPaint()

    cards := make([]dec.Widget, 0, maxServers)
    for i := 0; i < maxServers; i++ {
        cards = append(cards, serverCard(app, i))
    }

    playHandler := func(x, y int, b walk.MouseButton) {
        if b == walk.LeftButton {
            if srv, ok := app.serverAt(app.selIdx); ok {
                app.play(srv)
            }
        }
    }
    dlHandler := func(x, y int, b walk.MouseButton) {
        if b == walk.LeftButton {
            app.startDownload()
        }
    }
    cancelHandler := func(x, y int, b walk.MouseButton) {
        if b == walk.LeftButton {
            app.cancelDL.Store(true)
            app.syncStatus("Отмена…")
        }
    }
    launcherHandler := func(x, y int, b walk.MouseButton) {
        if b == walk.LeftButton {
            go app.updateLauncher()
        }
    }

    mwErr := dec.MainWindow{
        AssignTo:   &app.mw,
        Title:      "Rust 263 Launcher",
        Background: dB(colBg),
        MinSize:    dec.Size{Width: 1000, Height: 660},
        MaxSize:    dec.Size{Width: 1000, Height: 660}, // фикс: окно нельзя тянуть
        Size:       dec.Size{Width: 1000, Height: 660},
        Layout:     dec.VBox{MarginsZero: true, SpacingZero: true},
        Children: []dec.Widget{
            dec.Composite{
                Layout: dec.HBox{MarginsZero: true, SpacingZero: true},
                Children: []dec.Widget{
                    // ─── ЛЕВОЕ МЕНЮ (как в референсе: логотип, секции, пункты)
                    // Alignment HNear: walk-Layout «центрирует» остатки места вокруг
                    // каждого элемента (boxLayoutItems, halfExcessShare) — из-за этого
                    // меню прыгало при переключении вкладок. HNear прижимает всё влево.
                    dec.Composite{
                        Background: dB(colSide),
                        MinSize:    dec.Size{Width: 208},
                        MaxSize:    dec.Size{Width: 208},
                        Alignment:  dec.AlignHNearVNear,
                        Layout:     dec.VBox{Margins: dec.Margins{Left: 12, Right: 12, Top: 14, Bottom: 12}, Spacing: 2},
                        Children: []dec.Widget{
                            dec.ImageView{AssignTo: &app.logoView, Mode: dec.ImageViewModeZoom, MinSize: dec.Size{Height: 40}, MaxSize: dec.Size{Height: 44}},
                            dec.Label{AssignTo: &app.logoText, Text: "RUST 263", TextColor: colAccentHi, Font: fontTitle, Visible: false},
                            dec.Label{Text: "ПРИВАТНЫЙ ЛАУНЧЕР", TextColor: colTextDim, Font: fontSubtitle},
                            dec.VSpacer{Size: 10},
                            dec.Label{Text: "РАЗДЕЛЫ", TextColor: walk.RGB(0x78, 0x70, 0x68), Font: fontSection},
                            menuBtn(app, &app.tabSrv, "srv", "СЕРВЕРА", icons["server"], func(x, y int, b walk.MouseButton) { app.switchTab("srv") }),
                            menuBtn(app, &app.tabNews, "news", "НОВОСТИ", icons["news"], func(x, y int, b walk.MouseButton) { app.switchTab("news") }),
                            menuBtn(app, &app.tabDl, "dl", "ЗАГРУЗКИ", icons["download"], func(x, y int, b walk.MouseButton) { app.switchTab("dl") }),
                            dec.VSpacer{Size: 10},
                            dec.Label{Text: "ПРОЧЕЕ", TextColor: walk.RGB(0x78, 0x70, 0x68), Font: fontSection},
                            menuBtn(app, &app.discordBtn, "", "DISCORD", icons["discord"], func(x, y int, b walk.MouseButton) { app.openLink("discord") }),
                            menuBtn(app, &app.telegramBtn, "", "TELEGRAM", icons["telegram"], func(x, y int, b walk.MouseButton) { app.openLink("telegram") }),
                            menuBtn(app, &app.refreshBtn, "", "ОБНОВИТЬ", icons["refresh"], func(x, y int, b walk.MouseButton) { go app.refreshServers() }),
                            menuBtn(app, &app.settingsBtn, "", "НАСТРОЙКИ", icons["gear"], func(x, y int, b walk.MouseButton) { app.openSettings() }),
                            dec.VSpacer{StretchFactor: 1},
                            dec.Label{Text: "v " + launcherBuild, TextColor: colTextDim, Font: fontSubtitle},
                        },
                    },
                    // ─── КОНТЕНТ (правой панели нет — как просили)
                    // StretchFactor 200: фиксированный сайдбар (MaxSize 208) всё равно
                    // получает у walk коэффициент 1 и «съедает» половину избытка ширины
                    // (доля теряется на капе, остаток центрируется — чёрные поля вокруг
                    // меню и контента, разные на каждой вкладке). 200 отдаёт контенту
                    // ~99,5% избытка: остаток ≤3px, смещений нет, вёрстка одинакова
                    // на всех вкладках.
                    dec.Composite{
                        StretchFactor: 200,
                        Alignment:     dec.AlignHNearVNear,
                        Background:    dB(colContent),
                        Layout:        dec.VBox{MarginsZero: true, SpacingZero: true},
                        Children: []dec.Widget{
                            // НОВОСТИ
                            dec.Composite{
                                AssignTo:   &app.pageNews,
                                Visible:    false,
                                Background: dB(colContent),
                                Layout:     dec.VBox{Margins: dec.Margins{Left: 20, Right: 20, Top: 16, Bottom: 14}, Spacing: 8},
                                Children: []dec.Widget{
                                    dec.Label{Text: "Новости", TextColor: colText, Font: fontHeader},
                                    dec.TextEdit{
                                        AssignTo:      &app.newsEdit,
                                        ReadOnly:      true,
                                        VScroll:       true,
                                        StretchFactor: 1,
                                        Background:    dB(colInk),
                                        TextColor:     colText,
                                        Font:          fontUI,
                                        Text:          "Загрузка новостей…",
                                    },
                                },
                            },
                            // ЗАГРУЗКИ
                            dec.Composite{
                                AssignTo:   &app.pageDl,
                                Visible:    false,
                                Background: dB(colContent),
                                Layout:     dec.VBox{Margins: dec.Margins{Left: 20, Right: 20, Top: 16, Bottom: 14}, Spacing: 8},
                                Children: []dec.Widget{
                                    dec.Label{Text: "Загрузки", TextColor: colText, Font: fontHeader},
                                    dec.Label{AssignTo: &app.verLocal, Text: "Установленная версия: …", TextColor: colTextDim, Font: fontUI},
                                    dec.Label{AssignTo: &app.verRemote, Text: "Актуальная версия: …", TextColor: colTextDim, Font: fontUI},
                                    dec.Label{AssignTo: &app.lblUpdate, Visible: false, TextColor: colBad, Font: fontUIBold},
                                    dec.Label{AssignTo: &app.lblLauncherUpd, Visible: false, TextColor: colWarn, Font: fontUIBold},
                                    dec.VSpacer{Size: 4},
                                    // кнопки фиксированной ширины по центру: два HSpacer
                                    // делят лишнее место пополам и не дают VBox
                                    // растянуть кнопку на всю ширину страницы
                                    dec.Composite{
                                        Layout: dec.HBox{MarginsZero: true, SpacingZero: true},
                                        Children: []dec.Widget{
                                            dec.HSpacer{},
                                            framedBtn(&app.dlBtn, colContent, nil, "СКАЧАТЬ КЛИЕНТ", wfBigDL, colWhite, colTextDim, 44, 340, 0, true, dlHandler),
                                            dec.HSpacer{},
                                        },
                                    },
                                    dec.Composite{
                                        Layout: dec.HBox{MarginsZero: true, SpacingZero: true},
                                        Children: []dec.Widget{
                                            dec.HSpacer{},
                                            framedBtn(&app.cancelBtn, colContent, nil, "ОТМЕНА", wfBold, colBad, colBad, 36, 340, 0, false, cancelHandler),
                                            dec.HSpacer{},
                                        },
                                    },
                                    dec.Composite{
                                        Layout: dec.HBox{MarginsZero: true, SpacingZero: true},
                                        Children: []dec.Widget{
                                            dec.HSpacer{},
                                            framedBtn(&app.launcherBtn, colContent, nil, "ОБНОВИТЬ ЛАУНЧЕР", wfBold, colWarn, colTextDim, 36, 340, 0, false, launcherHandler),
                                            dec.HSpacer{},
                                        },
                                    },
                                    dec.VSpacer{Size: 4},
                                    dec.CustomWidget{
                                        AssignTo:            &app.pb,
                                        Background:          dB(colContent),
                                        MinSize:             dec.Size{Height: 16},
                                        MaxSize:             dec.Size{Height: 16}, // фикс высоты прогресс-бара
                                        InvalidatesOnResize: true,
                                        PaintMode:           dec.PaintBuffered,
                                        PaintPixels:         progressPaint(app),
                                    },
                                    dec.VSpacer{StretchFactor: 1},
                                    dec.Label{
                                        Text:      "Архив скачается, распакуется и удалится сам. Отмена не теряет прогресс.",
                                        TextColor: colTextDim,
                                        Font:      fontSubtitle,
                                    },
                                },
                            },
                            // СЕРВЕРА: шапка с поиском, прокручиваемый список карточек, нижняя ИГРАТЬ
                            dec.Composite{
                                AssignTo:   &app.pageSrv,
                                Visible:    false,
                                Background: dB(colContent),
                                Layout:     dec.VBox{Margins: dec.Margins{Left: 20, Right: 20, Top: 16, Bottom: 12}, Spacing: 8},
                                Children: []dec.Widget{
                                    dec.Composite{
                                        Layout: dec.HBox{MarginsZero: true, Spacing: 8},
                                        Children: []dec.Widget{
                                            dec.Label{Text: "Игровые сервера", TextColor: colText, Font: fontHeader},
                                            dec.Label{Text: "двойной клик — подключиться", TextColor: colTextDim, Font: fontSubtitle},
                                            dec.HSpacer{},
                                            dec.Label{AssignTo: &app.playersLbl, Text: "в сети: —", TextColor: colTextDim, Font: fontUI},
                                            dec.LineEdit{
                                                AssignTo:      &app.searchEdit,
                                                CueBanner:     "Поиск серверов…",
                                                Background:    dB(colInk),
                                                TextColor:     colText,
                                                Font:          fontUI,
                                                MinSize:       dec.Size{Width: 200, Height: 26},
                                                MaxSize:       dec.Size{Width: 240, Height: 26},
                                                OnTextChanged: func() { app.setFilter(app.searchEdit.Text()) },
                                            },
                                        },
                                    },
                                    dec.ScrollView{
                                        // 200: иначе ScrollView и ИГРАТЬ (обе greedy) делят высоту
                                        // пополам, доля ИГРАТЬ теряется на капе 56 — список карточек
                                        // сжимался, а страница «дышала» при приходе данных A2S.
                                        StretchFactor: 200,
                                        Background:    dB(colContent),
                                        Layout:        dec.VBox{MarginsZero: true, Spacing: 8},
                                        Children:      cards,
                                    },
                                    playBarBtn(&app.playBtn, playHandler),
                                    dec.Label{
                                        Text:      "Для игры нужен запущенный Steam и лицензия Rust. Без Steam клиент не запустится.",
                                        TextColor: colBad,
                                        Font:      fontSubtitle,
                                    },
                                },
                            },
                        },
                    },
                },
            },
            // ─── полоса обновления (внизу, над строкой статуса): видна, когда в
            // servers.json версия новее текущей сборки — в том числе после
            // отказа («Нет») в стартовом диалоге обновления. Клик запускает
            // самообновление.
            dec.CustomWidget{
                AssignTo:            &app.updateBar,
                Visible:             false,
                Background:          dB(colBg),
                MinSize:             dec.Size{Height: 34},
                MaxSize:             dec.Size{Height: 34},
                InvalidatesOnResize: true,
                PaintMode:           dec.PaintBuffered,
                PaintPixels:         updateBarPaint(&app.updateBar),
                OnMouseDown: func(x, y int, b walk.MouseButton) {
                    if b == walk.LeftButton {
                        go app.updateLauncher()
                    }
                },
            },
            // ─── строка статуса (внизу окна, общая для всех вкладок).
            // HSpacer делает композит greedy по горизонтали: без него его ширина
            // равна ширине текста, и строка статуса висит по центру окна.
            dec.Composite{
                Layout: dec.HBox{Margins: dec.Margins{Left: 20, Right: 20, Top: 4, Bottom: 6}, SpacingZero: true},
                Children: []dec.Widget{
                    dec.Label{AssignTo: &app.status, Text: "Готово.", TextColor: colTextDim, Font: fontUI},
                    dec.HSpacer{},
                },
            },
        },
    }.Create()
    if mwErr != nil {
        walk.MsgBox(nil, "Ошибка", mwErr.Error(), walk.MsgBoxIconError)
        return
    }

    // ЖЁСТКАЯ фиксация размера окна: declarative MaxSize у walk реальный ресайз
    // не ограничивает (в WM_GETMINMAXINFO задаётся только минимальный размер),
    // поэтому снимаем стили WS_THICKFRAME и WS_MAXIMIZEBOX — тянуть границу и
    // разворачивать окно нельзя.
    hwnd := app.mw.Handle()
    style := win.GetWindowLong(hwnd, win.GWL_STYLE)
    win.SetWindowLong(hwnd, win.GWL_STYLE, style&^(win.WS_THICKFRAME|win.WS_MAXIMIZEBOX))
    win.SetWindowPos(hwnd, 0, 0, 0, 0, 0,
        win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOZORDER|win.SWP_FRAMECHANGED)

    // логотип: картинка из exe; если декодировать не удалось — текстовый вариант
    if bmp := loadLogo(); bmp != nil {
        _ = app.logoView.SetImage(bmp)
        app.logoView.SetVisible(true)
    } else if app.logoText != nil {
        app.logoText.SetVisible(true)
    }

    // курсор-рука на кликабельных элементах
    hand := walk.CursorHand()
    for _, w := range []*walk.CustomWidget{
        app.playBtn, app.dlBtn, app.cancelBtn, app.launcherBtn, app.updateBar,
        app.tabNews, app.tabDl, app.tabSrv,
        app.discordBtn, app.telegramBtn, app.settingsBtn, app.refreshBtn,
    } {
        if w != nil {
            w.SetCursor(hand)
        }
    }
    for i := range app.cards {
        if app.cards[i].root != nil {
            app.cards[i].root.SetCursor(hand)
        }
    }

    // стартовая вкладка: нет клиента — сразу ЗАГРУЗКИ, иначе СЕРВЕРА
    if _, err := os.Stat(filepath.Join(app.settings.GameDir, "RustClient.exe")); err != nil {
        app.applyTabUI("dl")
        app.status.SetText("Клиент не найден — открой вкладку ЗАГРУЗКИ.")
    } else {
        app.applyTabUI("srv")
    }

    go app.refreshServers()
    go func() {
        t := time.NewTicker(60 * time.Second)
        for range t.C {
            if atomic.LoadInt32(&app.busy) == 0 {
                app.refreshServers()
            }
        }
    }()

    app.mw.Run()
}
