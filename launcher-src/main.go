// Rust 263 Launcher — лаунчер приватного сервера Rust (билд 263).
// Компоновка как у референс-лаунчера (Tirify-стиль), но БЕЗ правой панели:
// слева — меню с секциями РАЗДЕЛЫ (СЕРВЕРА / НОВОСТИ / ЗАГРУЗКИ) и ПРОЧЕЕ
// (DISCORD, TELEGRAM, ОБНОВИТЬ, НАСТРОЙКИ), справа — контент: шапка с поиском,
// список карточек серверов с чипами и пилюлей игроков, внизу градиентная
// ИГРАТЬ. Палитра красно-оранжевая вместо фиолетовой.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"embed"

	"rust263launcher/a2s"

	"github.com/lxn/walk"
	dec "github.com/lxn/walk/declarative"
	"github.com/lxn/win"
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
	GameDir        string            `json:"gameDir"`
	DownloadURL    string            `json:"downloadUrl"`
	ServersURL     string            `json:"serversUrl"`
	NewsURL        string            `json:"newsUrl"`        // свой news.json (пусто = вшитый GitHub)
	LastServer     string            `json:"lastServer"`     // host:port последнего сервера
	GraphicsPreset string            `json:"graphicsPreset"` // "", "low", "medium", "high" — пресет cfg/client.cfg
	FpsLimit       string            `json:"fpsLimit"`       // "", "60", "120", "144", "240", "0" (без лимита)
	GfxOverrides   map[string]string `json:"gfxOverrides"`   // персональные настройки поверх пресета (id настройки -> значение)
	MemMode        string            `json:"memMode"`        // "", "smooth1024", "smooth2048", "lowram" — режим памяти (gc.buffer/gc.interval)
	PriorityHigh   bool              `json:"priorityHigh"`   // запускать игру с высоким приоритетом
	GfxInit        bool              `json:"gfxInit"`        // настройки оптимизации уже сохранялись (true после первого
	// сохранения в диалоге или авто-включения пресета по умолчанию)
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
	lblGfx         *walk.Label // «Оптимизация: …» на вкладке ЗАГРУЗКИ
	newsEdit       *walk.TextEdit
	searchEdit     *walk.LineEdit // поиск по серверам в шапке
	logoView       *walk.ImageView
	logoText       *walk.Label
	pb             *walk.CustomWidget
	playBtn        *walk.CustomWidget
	dlBtn          *walk.CustomWidget
	cancelBtn      *walk.CustomWidget
	launcherBtn    *walk.CustomWidget // «ОБНОВИТЬ ЛАУНЧЕР» (видна при апдейте)
	updateBar      *walk.CustomWidget // полоса «доступно обновление лаунчера» внизу окна
	clientBar      *walk.CustomWidget // полоса «доступна новая версия клиента» внизу окна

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
	clientAsked int32          // авто-вопрос «скачать новую версию клиента?» уже был (1 раз за сессию)
	cancelDL    atomic.Bool
	mu          sync.Mutex // защищает servers, state и remote

	selIdx       int
	activeTab    string // news | dl | srv
	filter       string // поиск по имени сервера (шапка СЕРВЕРА), нижний регистр
	lastPct      int32
	lastClick    time.Time
	lastClickIdx int

	// прогресс скачивания по манифесту: dlBase — байты уже скачанных частей
	// (смещение прогресс-бара), dlTotal — общий размер всех частей, dlLabel —
	// подпись текущей части в строке статуса («Часть 2/12»). Используются только
	// горутиной скачивания.
	dlBase, dlTotal int64
	dlLabel         string
}

var defaultServers = []a2s.Server{
	{Name: "Rust 263 Private", Host: "138.124.184.116", Port: 28015},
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

// launcherDeclinedPath — ключ последнего ОТКЛОНЁННОГО предложения обновления
// («версия|размер exe»): чтобы окно «обновить лаунчер?» не всплывало при
// каждом запуске после «Нет». Полоса обновления и кнопка остаются на месте —
// обновиться вручную можно в любой момент; новая сборка (другая метка или
// размер) предложит себя снова.
func launcherDeclinedPath() string { return filepath.Join(appDir(), "launcher_declined.txt") }

func readLauncherDeclined() string {
	data, err := os.ReadFile(launcherDeclinedPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func writeLauncherDeclined(key string) {
	if key == "" {
		return
	}
	_ = os.MkdirAll(appDir(), 0o755)
	_ = os.WriteFile(launcherDeclinedPath(), []byte(key), 0o644)
}

// launcherUpdatedAtPath — время последнего успешного самообновления. После
// замены exe raw-CDN GitHub до ~5 минут может отдавать СТАРЫЙ размер файла:
// без паузы лаунчер видел бы ложную «пересборку» и предлагал обновление
// по кругу. Окно подавления (10 минут) заведомо шире кэша CDN.
func launcherUpdatedAtPath() string { return filepath.Join(appDir(), "launcher_updated_at.txt") }

func lastLauncherUpdated() time.Time {
	data, err := os.ReadFile(launcherUpdatedAtPath())
	if err != nil {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(data)))
	if err != nil {
		return time.Time{}
	}
	return t
}

func writeLauncherUpdatedAt() {
	_ = os.MkdirAll(appDir(), 0o755)
	_ = os.WriteFile(launcherUpdatedAtPath(), []byte(time.Now().Format(time.RFC3339)), 0o644)
}

// clientDeclinedPath — версия клиента, от которой игрок отказался в стартовом
// окне обновления («Нет»): чтобы вопрос не всплывал при каждом запуске.
// Полоса внизу окна и красная строка на вкладке ЗАГРУЗКИ остаются на месте —
// обновиться можно в любой момент; следующая версия (другая метка в
// servers.json) спросит снова.
func clientDeclinedPath() string { return filepath.Join(appDir(), "client_declined.txt") }

func readClientDeclined() string {
	data, err := os.ReadFile(clientDeclinedPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func writeClientDeclined(ver string) {
	if ver == "" {
		return
	}
	_ = os.MkdirAll(appDir(), 0o755)
	_ = os.WriteFile(clientDeclinedPath(), []byte(ver), 0o644)
}

// versionFilePath — метка версии клиента, лаунчер записывает её после
// успешной распаковки и сверяет с clientVersion из servers.json.
func versionFilePath(dir string) string { return filepath.Join(dir, "client_version.txt") }

// legacyClientVersion — версия, которую считаем установленной у игроков,
// скачавших клиент до появления манифеста (метка в client_version.txt была
// пустой): иначе первый запуск нового лаунчера предложил бы перекачать 22 ГБ.
const legacyClientVersion = "263"

// localVersion — установленная версия клиента (пусто = не установлен).
func localVersion(dir string) string {
	v, _ := clientVersionInfo(dir)
	return v
}

// clientVersionInfo — версия клиента И признак «ручной установки без метки»:
// legacy=true значит, что client_version.txt нет, но RustClient.exe на месте
// (клиент скачан вручную до появления лаунчера, версия — договорная
// legacyClientVersion). По этому признаку флаг legacyClientOutdated из
// servers.json предлагает таким игрокам обновиться — иначе «ручные» клиенты
// вечно считались свежими и предложение обновления до них не доходило
// («обнова клиента не пришла»).
func clientVersionInfo(dir string) (ver string, legacy bool) {
	data, err := os.ReadFile(versionFilePath(dir))
	if err == nil {
		if v := strings.TrimSpace(string(data)); v != "" {
			return v, false
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "RustClient.exe")); err == nil {
		return legacyClientVersion, true // клиент стоит, метки нет — считаем 263 и помечаем «ручную установку»
	}
	return "", false
}

// resolveGameDir — папка, в которой реально лежит RustClient.exe. Те, кто
// скачал клиент вручную (до появления лаунчера), часто оставляют дефолтный
// C:\Rust263 или указывают папку НАД клиентом, а распаковали архив в
// подпапку: поиск находит RustClient.exe на два уровня ниже и сам поправляет
// GameDir в settings.json — вручную ничего указывать не нужно.
func (a *App) resolveGameDir() string {
	dir := a.settings.GameDir
	if dir == "" {
		dir = `C:\Rust263`
	}
	if _, err := os.Stat(filepath.Join(dir, "RustClient.exe")); err == nil {
		return dir
	}
	// ищем рядом с указанной папкой и рядом с самим лаунчером
	roots := []string{dir}
	if exe, err := os.Executable(); err == nil {
		if ld := filepath.Dir(exe); ld != dir {
			roots = append(roots, ld)
		}
	}
	for _, root := range roots {
		if found, _ := findClientDir(root, 2, 0); found != "" {
			a.settings.GameDir = found
			_ = saveSettings(a.settings)
			return found
		}
	}
	return dir
}

// findClientDir — RustClient.exe в подпапках root на глубине depth.
// scanned ограничивает объём обхода (рядом с корнем диска не зависаем).
func findClientDir(root string, depth, scanned int) (string, int) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", scanned
	}
	scanned++
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(root, e.Name()))
		}
	}
	for _, p := range dirs {
		if _, err := os.Stat(filepath.Join(p, "RustClient.exe")); err == nil {
			return p, scanned
		}
	}
	if depth <= 0 || scanned > 500 {
		return "", scanned
	}
	for _, p := range dirs {
		f, s := findClientDir(p, depth-1, scanned)
		scanned = s
		if f != "" {
			return f, scanned
		}
	}
	return "", scanned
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
	// ОПТИМИЗАЦИЯ ПО УМОЛЧАНИЮ. До 06.12.2026 пресет у всех был «Не менять»
	// (пустая строка), effectiveGfx возвращал пустую карту и writeClientCfg не
	// писал в cfg/client.cfg ни одной строки — «настройки с оптимизацией»
	// реально не применялись, хотя лаунчер обновился (жалоба: «оптимизация не
	// пришла, у меня дефолтная версия»). Тем, кто ни разу не сохранял настройки
	// (gfxInit=false, все поля пусты), один раз включаем «Средняя — баланс»
	// («графика как в новом Rust»). Осознанный выбор игрока (в т.ч. «Не
	// менять», другой пресет, персональные значения) gfxInit=true не трогаем.
	if !s.GfxInit {
		s.GfxInit = true
		if s.GraphicsPreset == "" && len(s.GfxOverrides) == 0 &&
			s.MemMode == "" && s.FpsLimit == "" && !s.PriorityHigh {
			s.GraphicsPreset = "medium"
		}
		_ = saveSettings(s)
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

// downloadSources — ссылки на архив клиента по приоритету: downloadUrl из
// servers.json, затем зеркала downloadMirrors (запасные хостинги — например
// страница gofile при лежащем прямом хосте или Яндекс.Диск), затем зашитая
// ссылка. Пустые строки и дубликаты пропускаются.
func (a *App) downloadSources(primary string) []string {
	a.mu.Lock()
	mirrors := append([]string(nil), a.remote.DownloadMirrors...)
	a.mu.Unlock()
	out := make([]string, 0, 2+len(mirrors))
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		for _, x := range out {
			if strings.EqualFold(x, u) {
				return
			}
		}
		out = append(out, u)
	}
	add(primary)
	for _, m := range mirrors {
		add(m)
	}
	add(defaultClientURL)
	if len(out) == 0 {
		out = []string{primary}
	}
	return out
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
	a.resolveGameDir() // нашёл клиент в подпапке — GameDir поправлен и сохранён
	exe := filepath.Join(a.settings.GameDir, "RustClient.exe")
	if _, err := os.Stat(exe); err != nil {
		r := walk.MsgBox(a.mw, "Клиент не найден",
			fmt.Sprintf("RustClient.exe не найден в папке:\n%s\n(проверены и подпапки рядом)\n\n"+
				"Если клиент уже скачан вручную — укажи его папку в «НАСТРОЙКИ».\n"+
				"Скачать клиент сейчас?", a.settings.GameDir),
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
	// настройки графики применяются перед каждым запуском: если игра на выходе
	// переписала client.cfg своими значениями — лаунчер вернёт свои
	if err := a.writeClientCfg(); err != nil {
		a.syncStatus("Настройки графики не применены: " + err.Error())
	}
	args := []string{"+connect", net.JoinHostPort(srv.Host, strconv.Itoa(srv.Port))}
	// режим экрана/разрешение — параметры движка Unity, работают на любой сборке
	args = append(args, launchScreenArgs(a.settings.GfxOverrides)...)
	cmd := exec.Command(exe, args...)
	cmd.Dir = a.settings.GameDir
	if err := cmd.Start(); err != nil {
		walk.MsgBox(a.mw, "Ошибка", "Не удалось запустить игру: "+err.Error(), walk.MsgBoxIconError)
		return
	}
	if a.settings.PriorityHigh {
		setHighPriority(cmd.Process.Pid)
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

// ---------------------------------------------------------------- главный цикл

// cleanupAfterUpdate — приведение папки в порядок после самообновления.
// Windows не даёт перезаписать ЗАПУЩЕННЫЙ exe, поэтому при сбое подмены
// новый файл кладётся рядом как Rust263Launcher_new.exe, а после обычного
// обновления мог оставаться Rust263Launcher_old.exe. Пользователю нужна
// одна версия: запущенный _new.exe при старте сам переименовывается в
// каноничный Rust263Launcher.exe и перезапускается, хвосты (_old.exe,
// .update) просто удаляются — они не запущены и удаляются свободно.
func cleanupAfterUpdate() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dir := filepath.Dir(exe)
	if strings.EqualFold(filepath.Base(exe), "Rust263Launcher_new.exe") {
		// os.Rename на Windows = MoveFileEx с заменой: не запущенный старый
		// exe подменится сразу; запущенный — нет (останемся под именем _new
		// до следующего запуска, это не ошибка)
		canonical := filepath.Join(dir, "Rust263Launcher.exe")
		if rerr := os.Rename(exe, canonical); rerr == nil {
			cmd := exec.Command(canonical)
			cmd.Dir = dir
			if cmd.Start() == nil {
				os.Exit(0)
			}
		}
	}
	for _, junk := range []string{"Rust263Launcher_old.exe", "Rust263Launcher.update"} {
		_ = os.Remove(filepath.Join(dir, junk))
	}
}

func main() {
	app := &App{settings: loadSettings(), state: map[int]a2s.ServerInfo{}}
	cleanupAfterUpdate()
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
									dec.Label{AssignTo: &app.lblGfx, Text: "Оптимизация: …", TextColor: colTextDim, Font: fontUI},
									dec.Label{AssignTo: &app.lblUpdate, Visible: false, TextColor: colBad, Font: fontUIBold},
									dec.Label{AssignTo: &app.lblLauncherUpd, Visible: false, TextColor: colWarn, Font: fontUIBold},
									dec.VSpacer{Size: 4},
									// кнопки фиксированной ширины по центру: два HSpacer
									// делят лишнее место пополам и не дают VBox
									// растянуть кнопку на всю ширину страницы
									dec.Composite{
										// фикс высоты ряда: walk не учитывает
										// Min/Max у CustomWidget и растягивал
										// кнопку на всю свободную высоту
										MinSize: dec.Size{Height: 44},
										MaxSize: dec.Size{Height: 44},
										Layout:  dec.HBox{MarginsZero: true, SpacingZero: true},
										Children: []dec.Widget{
											dec.HSpacer{},
											framedBtn(&app.dlBtn, colContent, nil, "СКАЧАТЬ КЛИЕНТ", wfBigDL, colWhite, colTextDim, 44, 340, 0, true, dlHandler),
											dec.HSpacer{},
										},
									},
									dec.Composite{
										MinSize: dec.Size{Height: 36},
										MaxSize: dec.Size{Height: 36}, // фикс высоты ряда (см. СКАЧАТЬ КЛИЕНТ)
										Layout:  dec.HBox{MarginsZero: true, SpacingZero: true},
										Children: []dec.Widget{
											dec.HSpacer{},
											framedBtn(&app.cancelBtn, colContent, nil, "ОТМЕНА", wfBold, colBad, colBad, 36, 340, 0, false, cancelHandler),
											dec.HSpacer{},
										},
									},
									dec.Composite{
										MinSize: dec.Size{Height: 36},
										MaxSize: dec.Size{Height: 36}, // фикс высоты ряда (см. СКАЧАТЬ КЛИЕНТ)
										Layout:  dec.HBox{MarginsZero: true, SpacingZero: true},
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
			// ─── полоса обновления КЛИЕНТА (внизу): видна, пока в servers.json
			// версия новее установленной (или «ручная» установка помечена
			// устаревшей) — в том числе после отказа в стартовом диалоге. Клик
			// открывает вкладку ЗАГРУЗКИ и запускает скачивание.
			dec.CustomWidget{
				AssignTo:            &app.clientBar,
				Visible:             false,
				Background:          dB(colBg),
				MinSize:             dec.Size{Height: 34},
				MaxSize:             dec.Size{Height: 34},
				InvalidatesOnResize: true,
				PaintMode:           dec.PaintBuffered,
				PaintPixels:         clientBarPaint(&app.clientBar),
				OnMouseDown: func(x, y int, b walk.MouseButton) {
					if b == walk.LeftButton {
						app.applyTabUI("dl")
						go app.startDownload()
					}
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
		app.playBtn, app.dlBtn, app.cancelBtn, app.launcherBtn, app.updateBar, app.clientBar,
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
	// (resolveGameDir находит клиент в подпапках и правит GameDir)
	if _, err := os.Stat(filepath.Join(app.resolveGameDir(), "RustClient.exe")); err != nil {
		app.applyTabUI("dl")
		app.status.SetText("Клиент не найден — открой вкладку ЗАГРУЗКИ.")
	} else {
		app.applyTabUI("srv")
		// сразу видно, что оптимизация включена и куда пишется — раньше
		// пресет молча применялся только при запуске игры, и казалось,
		// что «настройки не пришли»
		app.status.SetText("Готово. " + app.gfxStateText())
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
