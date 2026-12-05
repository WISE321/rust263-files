package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ---------------------------------------------------------------- модель настроек

// gfxOption — один вариант индивидуальной настройки: подпись + значение convar.
type gfxOption struct {
	name  string
	value string
}

// gfxSetting — одна настройка клиента «как в новом Rust».
//
//	id     — ключ в settings.GfxOverrides (персональный выбор игрока);
//	cvars  — convars, в которые пишется значение. Алиасы для разных сборок:
//	         клиент молча игнорирует неизвестные его версии имена, поэтому
//	         можно писать новое и старое имя одновременно;
//	low/medium/high — значение внутри пресетов ("" — в пресет не входит и
//	         применяется только персональный выбор игрока);
//	opts   — варианты индивидуальной настройки в диалоге; nil = настройка
//	         управляется только пресетом (в диалоге не показывается).
type gfxSetting struct {
	id     string
	cvars  []string
	label  string
	page   int // 1 — «Графика», 2 — «Тени и эффекты», 3 — «Экран»
	low    string
	medium string
	high   string
	opts   []gfxOption
}

func boolOpts() []gfxOption {
	return []gfxOption{{"Выкл", "false"}, {"Вкл", "true"}}
}

func zeroOneOpts() []gfxOption {
	return []gfxOption{{"Выкл", "0"}, {"Вкл", "1"}}
}

func numOpts(values ...string) []gfxOption {
	o := make([]gfxOption, 0, len(values))
	for _, v := range values {
		o = append(o, gfxOption{name: v, value: v})
	}
	return o
}

// gfxSettings — полный список управляемых настроек (пресеты + персональные).
// Источник имён и диапазонов: официальная консоль клиента Rust
// (graphics.*, water.*, grass.*, tree.*, mesh.*, terrain.*, decor.*,
// particle.*, effects.*, fps.*, gc.*) — те же ползунки, что в меню нового
// Rust. Неизвестные сборке клиента имена молча игнорируются игрой.
var gfxSettings = []gfxSetting{

	// ---------- страница «Графика»: мир и качество
	{id: "graphics.drawdistance", cvars: []string{"graphics.drawdistance"}, label: "Дальность прорисовки", page: 1,
		low: "1500", medium: "2000", high: "2500", opts: numOpts("500", "750", "1000", "1500", "2000", "2500")},
	{id: "graphics.lodbias", cvars: []string{"graphics.lodbias"}, label: "Детализация (LOD)", page: 1,
		low: "0.5", medium: "1", high: "2", opts: numOpts("0.5", "1", "1.5", "2", "3")},
	{id: "mesh.quality", cvars: []string{"mesh.quality"}, label: "Качество объектов", page: 1,
		low: "50", medium: "100", high: "200", opts: numOpts("0", "25", "50", "100", "150", "200")},
	{id: "tree.quality", cvars: []string{"tree.quality"}, label: "Качество деревьев", page: 1,
		low: "50", medium: "100", high: "200", opts: numOpts("0", "25", "50", "100", "150", "200")},
	{id: "tree.meshes", cvars: []string{"tree.meshes"}, label: "Мешей деревьев", page: 1,
		low: "25", medium: "50", high: "100", opts: numOpts("10", "25", "50", "75", "100")},
	{id: "terrain.quality", cvars: []string{"terrain.quality"}, label: "Качество рельефа", page: 1,
		low: "25", medium: "50", high: "100", opts: numOpts("0", "25", "50", "75", "100")},
	{id: "grass.quality", cvars: []string{"grass.quality"}, label: "Плотность травы", page: 1,
		low: "0", medium: "50", high: "100", opts: numOpts("0", "25", "50", "75", "100")},
	{id: "grass.displacement", cvars: []string{"grass.displacement", "grass.disp_trample"}, label: "Деформация травы", page: 1,
		low: "false", medium: "true", high: "true", opts: boolOpts()}, {id: "terrain.pvt", cvars: []string{"terrain.pvt"}, label: "Вирт. текстуры рельефа", page: 1,
		low: "false", medium: "true", high: "true", opts: boolOpts()},
	{id: "graphics.occlusionculling", cvars: []string{"graphics.occlusionculling"}, label: "Отсечение невидимого", page: 1,
		low: "true", medium: "true", high: "true", opts: boolOpts()},
	// terrain.pvt: виртуальные текстуры рельефа. На слабых видеокартах и при
	// нехватке видеопамяти вызывают «мыло» и подгрузку текстур со статтерами —
	// в пресете «Низкая» выключаются (частое лекарство из гайдов против фризов).
	// graphics.occlusionculling: отсечение невидимой геометрии — включено =
	// выше FPS; OFF нужен лишь тем, кто ловит «невидимых» игроков за укрытиями.
	{id: "decor.quality", cvars: []string{"decor.quality"}, label: "Качество декора", page: 1,
		low: "0", medium: "50", high: "100", opts: numOpts("0", "25", "50", "75", "100")},
	{id: "particle.quality", cvars: []string{"particle.quality"}, label: "Качество частиц", page: 1,
		low: "25", medium: "75", high: "100", opts: numOpts("0", "25", "50", "75", "100")},
	{id: "water.quality", cvars: []string{"water.quality"}, label: "Качество воды", page: 1,
		low: "0", medium: "1", high: "2", opts: numOpts("0", "1", "2")},
	{id: "water.reflections", cvars: []string{"water.reflections"}, label: "Отражения в воде", page: 1,
		low: "0", medium: "1", high: "2", opts: numOpts("0", "1", "2")},
	{id: "graphicssettings.globaltexturemipmaplimit", cvars: []string{"graphicssettings.globaltexturemipmaplimit"}, label: "Качество текстур", page: 1,
		low: "1", medium: "0", high: "0",
		opts: []gfxOption{{"Высокое (0)", "0"}, {"Среднее (1)", "1"}, {"Низкое (2)", "2"}}},
	{id: "graphics.af", cvars: []string{"graphics.af"}, label: "Фильтрация (AF)", page: 1,
		low: "2", medium: "8", high: "16", opts: numOpts("1", "2", "4", "8", "16")},
	{id: "graphics.shaderlod", cvars: []string{"graphics.shaderlod"}, label: "Уровень шейдеров", page: 1,
		low: "200", medium: "400", high: "600", opts: numOpts("100", "200", "300", "400", "600")},
	{id: "graphics.renderscale", cvars: []string{"graphics.renderscale"}, label: "Масштаб рендера", page: 1,
		low: "0.75", medium: "1", high: "1",
		opts: []gfxOption{{"0.5 — быстро, мыльно", "0.5"}, {"0.6", "0.6"}, {"0.75", "0.75"}, {"0.85", "0.85"}, {"1.0 — родной", "1"}}},
	// grass.distance / grass.disp_distance: дальность прорисовки травы —
	// второе имя для старых сборок клиента (клиент молча игнорирует
	// неизвестное ему имя, поэтому пишем оба).

	// ---------- страница «Тени и эффекты»
	{id: "graphics.shadowquality", cvars: []string{"graphics.shadowquality"}, label: "Качество теней", page: 2,
		low: "0", medium: "1", high: "2",
		opts: []gfxOption{{"Нет (0)", "0"}, {"Низкое (1)", "1"}, {"Среднее (2)", "2"}, {"Высокое (3)", "3"}}},
	{id: "graphics.shadowdistance", cvars: []string{"graphics.shadowdistance"}, label: "Дистанция теней", page: 2,
		low: "50", medium: "250", high: "1000", opts: numOpts("50", "100", "200", "500", "1000")},
	{id: "graphics.shadowcascades", cvars: []string{"graphics.shadowcascades"}, label: "Каскады теней", page: 2,
		low: "1", medium: "1", high: "2", opts: numOpts("1", "2", "4")},
	{id: "graphics.shadowlights", cvars: []string{"graphics.shadowlights"}, label: "Свет с тенями (макс.)", page: 2,
		low: "0", medium: "1", high: "3", opts: numOpts("0", "1", "2", "3")},
	{id: "graphics.grassshadows", cvars: []string{"graphics.grassshadows"}, label: "Тени от травы", page: 2,
		low: "false", medium: "false", high: "true", opts: boolOpts()},
	{id: "graphics.contactshadows", cvars: []string{"graphics.contactshadows"}, label: "Контактные тени", page: 2,
		low: "false", medium: "false", high: "true", opts: boolOpts()},
	{id: "effects.antialiasing", cvars: []string{"effects.antialiasing", "effects.aa"}, label: "Сглаживание", page: 2,
		low: "1", medium: "2", high: "2",
		opts: []gfxOption{{"Выкл (0)", "0"}, {"FXAA (1)", "1"}, {"SMAA (2)", "2"}, {"TSSAA (3)", "3"}}},
	{id: "effects.ao", cvars: []string{"effects.ao"}, label: "Затенение (AO)", page: 2,
		low: "false", medium: "true", high: "true", opts: boolOpts()},
	{id: "effects.bloom", cvars: []string{"effects.bloom"}, label: "Свечение (Bloom)", page: 2,
		low: "false", medium: "false", high: "true", opts: boolOpts()},
	{id: "effects.shafts", cvars: []string{"effects.shafts"}, label: "Солнечные лучи", page: 2,
		low: "false", medium: "false", high: "true", opts: boolOpts()},
	{id: "effects.sharpen", cvars: []string{"effects.sharpen"}, label: "Резкость", page: 2,
		low: "false", medium: "true", high: "true", opts: boolOpts()},
	{id: "graphics.dof", cvars: []string{"graphics.dof"}, label: "Размытие (DOF)", page: 2,
		low: "false", medium: "false", high: "false", opts: boolOpts()},
	{id: "graphics.parallax", cvars: []string{"graphics.parallax"}, label: "Параллакс-текстуры", page: 2,
		low: "0", medium: "1", high: "2", opts: numOpts("0", "1", "2")},
	{id: "graphics.clouds", cvars: []string{"graphics.clouds"}, label: "Облака", page: 2,
		low: "false", medium: "false", high: "true", opts: boolOpts()},
	{id: "effects.maxgibs", cvars: []string{"effects.maxgibs", "graphics.maxgibs"}, label: "Обломки (макс.)", page: 2,
		low: "0", medium: "100", high: "1000",
		opts: []gfxOption{{"0 — выключить", "0"}, {"100", "100"}, {"500", "500"}, {"1000", "1000"}, {"2000", "2000"}}},

	// ---------- страница «Экран»
	{id: "graphics.fov", cvars: []string{"graphics.fov"}, label: "Поле зрения (FOV)", page: 3,
		opts: numOpts("70", "75", "80", "85", "90")},
	{id: "graphics.vm_fov_scale", cvars: []string{"graphics.vm_fov_scale"}, label: "Оружие крупно", page: 3,
		opts: boolOpts()},
	{id: "graphics.vsync", cvars: []string{"graphics.vsync"}, label: "Верт. синхронизация", page: 3,
		opts: zeroOneOpts()},
	{id: "graphics.screenmode", cvars: []string{"graphics.screenmode"}, label: "Режим экрана", page: 3,
		opts: []gfxOption{{"Полный экран (1)", "1"}, {"Оконный (2)", "2"}}},
	{id: "graphics.resolution", cvars: []string{"graphics.resolution"}, label: "Разрешение", page: 3,
		opts: numOpts("1280x720", "1600x900", "1920x1080", "2560x1440")},
	{id: "fps.limitinbackground", cvars: []string{"fps.limitinbackground"}, label: "Лимит FPS в фоне", page: 3,
		opts: zeroOneOpts()},
	{id: "fps.limitinmenu", cvars: []string{"fps.limitinmenu"}, label: "Лимит FPS в меню", page: 3,
		opts: zeroOneOpts()},

	// ---------- только через пресеты (в диалоге не показываются)
	{id: "graphics.hlod", cvars: []string{"graphics.hlod"}, label: "", low: "true", medium: "true", high: "true"},
	{id: "graphicssettings.enablelodcrossfade", cvars: []string{"graphicssettings.enablelodcrossfade"}, label: "", low: "false", medium: "true", high: "true"},
	{id: "graphics.aggressiveshadowlod", cvars: []string{"graphics.aggressiveshadowlod"}, label: "", low: "true", medium: "true", high: "false"},
	{id: "graphics.aggressiveshadowlodwearable", cvars: []string{"graphics.aggressiveshadowlodwearable"}, label: "", low: "true", medium: "true", high: "false"},
	{id: "graphics.impostorshadows", cvars: []string{"graphics.impostorshadows"}, label: "", low: "false", medium: "false", high: "true"},
	{id: "effects.lensdirt", cvars: []string{"effects.lensdirt"}, label: "", low: "false", medium: "false", high: "false"},
	{id: "effects.motionblur", cvars: []string{"effects.motionblur"}, label: "", low: "false", medium: "false", high: "false"},
	{id: "effects.vignet", cvars: []string{"effects.vignet"}, label: "", low: "false", medium: "false", high: "false"},
	{id: "effects.hurtoverlay", cvars: []string{"effects.hurtoverlay"}, label: "", low: "false", medium: "false", high: "false"},
	{id: "effects.otherplayerslightflares", cvars: []string{"effects.otherplayerslightflares"}, label: "", low: "false", medium: "false", high: "false"},
	{id: "sss.enabled", cvars: []string{"sss.enabled"}, label: "", low: "false", medium: "false", high: "true"},
	{id: "effects.creationeffects", cvars: []string{"effects.creationeffects"}, label: "", low: "false", medium: "false", high: "true"},
	{id: "reflection.planarreflections", cvars: []string{"reflection.planarreflections"}, label: "", low: "false", medium: "false", high: "false"},
	{id: "graphicssettings.softparticles", cvars: []string{"graphicssettings.softparticles"}, label: "", low: "false", medium: "true", high: "true"},
	{id: "graphicssettings.particleraycastbudget", cvars: []string{"graphicssettings.particleraycastbudget"}, label: "", low: "256", medium: "1024", high: "1024"},
	{id: "grass.distance", cvars: []string{"grass.distance", "grass.disp_distance"}, label: "", low: "0", medium: "80", high: "100"},
	{id: "player.eye_blinking", cvars: []string{"player.eye_blinking"}, label: "", low: "false", medium: "true", high: "true"},
	{id: "player.eye_movement", cvars: []string{"player.eye_movement"}, label: "", low: "false", medium: "true", high: "true"},
	// player.eye_blinking / player.eye_movement: анимация глаз (моргание,
	// движение зрачков) — чистый расход процессора на слабых ПК, в пресете
	// «Низкая» отключается (стандартный пункт из гайдов по FPS).
	{id: "graphics.maxqueuedframes", cvars: []string{"graphics.maxqueuedframes"}, label: "", low: "1", medium: "1", high: "1"},
	{id: "legs.enablelegs", cvars: []string{"legs.enablelegs"}, label: "", low: "false", medium: "true", high: "true"},
	{id: "player.footik", cvars: []string{"player.footik"}, label: "", low: "false", medium: "true", high: "true"},
	{id: "ui.showinventoryplayer", cvars: []string{"ui.showinventoryplayer"}, label: "", low: "false", medium: "true", high: "true"},
}

// ---------------------------------------------------------------- пресеты

// gfxPresets — «настройки как в современном Rust» для слабых ПК: три пресета
// (низкий = максимум FPS, средний = баланс, высокий = красота). Значения —
// документированные convars клиента Rust, которые игра сама пишет в
// cfg/client.cfg. Клиент игнорирует неизвестные его сборке convars (строка в
// консоли), поэтому пресет безопасен на любой версии. Персональные настройки
// (чувствительность, звук, бинды) не входят в список и не трогаются.
var gfxPresets = map[string]map[string]string{}

// gfxManaged — все convars, которыми управляет лаунчер (чтобы вычищать свои
// старые строки из client.cfg перед записью новых).
var gfxManaged = map[string]bool{}

// legacyManaged — имена из старых версий лаунчера: в пресетах их больше нет,
// но старые строки игроков надо вычищать из client.cfg.
var legacyManaged = []string{"graphics.shadowmode"}

func init() {
	for _, s := range gfxSettings {
		for _, c := range s.cvars {
			gfxManaged[c] = true
		}
		if s.low == "" {
			continue
		}
		if gfxPresets["low"] == nil {
			gfxPresets["low"], gfxPresets["medium"], gfxPresets["high"] = map[string]string{}, map[string]string{}, map[string]string{}
		}
		for _, c := range s.cvars {
			gfxPresets["low"][c] = s.low
			gfxPresets["medium"][c] = s.medium
			gfxPresets["high"][c] = s.high
		}
	}
	for _, c := range legacyManaged {
		gfxManaged[c] = true
	}
	gfxManaged["fps.limit"] = true
	gfxManaged["gc.buffer"] = true
	gfxManaged["gc.interval"] = true
}

// presetNames — подписи для диалога настроек (порядок = индексы ComboBox).
var presetNames = []string{"Не менять (как в игре)", "Низкая — максимум FPS", "Средняя — баланс", "Высокая — красота"}
var presetKeys = []string{"", "low", "medium", "high"}

var fpsNames = []string{"Не менять", "60", "120", "144", "240", "Без лимита"}
var fpsKeys = []string{"", "60", "120", "144", "240", "0"}

// ---------------------------------------------------------------- память (ОЗУ)

// Режимы работы сборщика мусора — главный инструмент против фризов и
// чрезмерного потребления ОЗУ (см. gc.buffer / gc.interval):
//   - gc.buffer — буфер сборщика мусора в МБ (в игре по умолчанию 256).
//     Больше буфер = реже циклы сборки = меньше фризов, но выше расход ОЗУ;
//     ставить 1024+ разумно от 16 ГБ ОЗУ.
//   - gc.interval — интервал принудительной сборки (сек). Меньше интервал =
//     чаще сборка = ниже пиковое потребление памяти.
var memNames = []string{
	"Не менять",
	"Меньше фризов — буфер GC 1024 МБ",
	"Меньше фризов — буфер GC 2048 МБ (16+ ГБ ОЗУ)",
	"Экономия ОЗУ — частая сборка мусора",
}
var memKeys = []string{"", "smooth1024", "smooth2048", "lowram"}
var memConvars = map[string]map[string]string{
	"smooth1024": {"gc.buffer": "1024"},
	"smooth2048": {"gc.buffer": "2048"},
	"lowram":     {"gc.buffer": "256", "gc.interval": "30"},
}

func memIndex(key string) int {
	for i, k := range memKeys {
		if k == key {
			return i
		}
	}
	return 0
}

// ---------------------------------------------------------------- выборки

func presetIndex(key string) int {
	for i, k := range presetKeys {
		if k == key {
			return i
		}
	}
	return 0
}

func fpsIndex(key string) int {
	for i, k := range fpsKeys {
		if k == key {
			return i
		}
	}
	return 0
}

// overrideIndex — индекс индивидуальной настройки по сохранённому значению
// (0 = «Не менять»).
func overrideIndex(s gfxSetting, val string) int {
	for i, o := range s.opts {
		if o.value == val {
			return i + 1
		}
	}
	return 0
}

// overrideValue — значение по индексу комбобокса (0 = не менять).
func overrideValue(s gfxSetting, idx int) string {
	if idx <= 0 || idx > len(s.opts) {
		return ""
	}
	return s.opts[idx-1].value
}

// overrideNames — подписи комбобокса: «Не менять» + варианты настройки.
func overrideNames(s gfxSetting) []string {
	names := make([]string, 0, len(s.opts)+1)
	names = append(names, "Не менять")
	for _, o := range s.opts {
		names = append(names, o.name)
	}
	return names
}

// launchScreenArgs — параметры запуска Unity по индивидуальным настройкам
// экрана. Работают на любой сборке клиента (это параметры движка, а не convars).
func launchScreenArgs(ov map[string]string) []string {
	var args []string
	switch ov["graphics.screenmode"] {
	case "1":
		args = append(args, "-screen-fullscreen", "1")
	case "2":
		args = append(args, "-screen-fullscreen", "0")
	}
	if res := ov["graphics.resolution"]; res != "" {
		if i := strings.IndexByte(res, 'x'); i > 0 {
			args = append(args, "-screen-width", res[:i], "-screen-height", res[i+1:])
		}
	}
	return args
}

// ---------------------------------------------------------------- запись cfg

// effectiveGfx — итоговые значения convars: пресет + персональные настройки
// поверх него + режим памяти + лимит FPS.
func (a *App) effectiveGfx() map[string]string {
	vals := map[string]string{}
	if p, ok := gfxPresets[a.settings.GraphicsPreset]; ok {
		for k, v := range p {
			vals[k] = v
		}
	}
	for _, s := range gfxSettings {
		if v := strings.TrimSpace(a.settings.GfxOverrides[s.id]); v != "" {
			for _, c := range s.cvars {
				vals[c] = v
			}
		}
	}
	for k, v := range memConvars[a.settings.MemMode] {
		vals[k] = v
	}
	if f := a.settings.FpsLimit; f != "" {
		if f == "0" {
			f = "-1" // «без лимита»: у клиента лимит снимает -1
		}
		vals["fps.limit"] = f
	}
	return vals
}

// gfxStateText — состояние оптимизации одной строкой для интерфейса
// (статусная строка внизу окна, строка на вкладке ЗАГРУЗКИ и сообщение после
// сохранения настроек). Нужно, чтобы оптимизация была ВИДНА игроку: раньше
// пресет молча применялся при запуске игры, и складывалось ощущение, что
// «настройки с оптимизацией не пришли».
func (a *App) gfxStateText() string {
	var parts []string
	if a.settings.GraphicsPreset != "" {
		parts = append(parts, "пресет «"+presetNames[presetIndex(a.settings.GraphicsPreset)]+"»")
	}
	personal := 0
	for _, v := range a.settings.GfxOverrides {
		if strings.TrimSpace(v) != "" {
			personal++
		}
	}
	if personal > 0 {
		parts = append(parts, fmt.Sprintf("персональных настроек: %d", personal))
	}
	if a.settings.MemMode != "" {
		parts = append(parts, "память: "+memNames[memIndex(a.settings.MemMode)])
	}
	if a.settings.FpsLimit != "" {
		if a.settings.FpsLimit == "0" {
			parts = append(parts, "FPS без лимита")
		} else {
			parts = append(parts, "лимит FPS "+a.settings.FpsLimit)
		}
	}
	if a.settings.PriorityHigh {
		parts = append(parts, "высокий приоритет")
	}
	if len(parts) == 0 {
		return "Оптимизация выключена (в НАСТРОЙКАХ выбрано «Не менять»)"
	}
	return "Оптимизация: " + strings.Join(parts, ", ") + " — пишется в cfg\\client.cfg"
}

// writeClientCfg — записать настройки в cfg/client.cfg папки игры. Читает
// существующий файл, вычищает свои строки (managed) и дописывает новые;
// всё остальное (чувствительность, звук, бинды) остаётся как было.
// Вызывается перед каждым запуском игры: если игра на выходе переписала
// client.cfg своими значениями, настройки всё равно применятся.
func (a *App) writeClientCfg() error {
	vals := a.effectiveGfx()
	if len(vals) == 0 {
		return nil
	}
	dir := filepath.Join(a.settings.GameDir, "cfg")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "client.cfg")
	var kept []string
	if data, err := os.ReadFile(path); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(line)
			if t != "" {
				cmd := strings.ToLower(strings.Fields(t)[0])
				if gfxManaged[cmd] {
					continue // наша строка — перепишется ниже
				}
			}
			kept = append(kept, line)
		}
	}
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys) // стабильный порядок: между запусками файл не «прыгает»
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + " " + vals[k] + "\n")
	}
	b.WriteString("\n")
	for _, l := range kept {
		b.WriteString(l + "\n")
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}
