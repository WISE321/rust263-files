package main

// ---------------------------------------------------------------- расширенные настройки

// Расширенные настройки клиента: convars, которых НЕТ в меню настроек игры
// (ESC → НАСТРОЙКИ) — обычно их правят только через консоль F1 или файлом.
// Лаунчер даёт им нормальный интерфейс и пишет изменения в cfg/client.cfg
// сразу — в реальном времени, без кнопки «Сохранить»; игра применит значения
// при следующем запуске. Всё, что в игре меняется само (пресеты качества,
// тени, вода, трава, деревья, сглаживание, разрешение, FPS, прицел), сюда не
// входит — там лаунчер игру не дублирует. Личные значения (сенса, бинды,
// звук) не трогаются. Список параметров — источник истины tools/gen_client_cfg.py.

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/lxn/walk"
	dec "github.com/lxn/walk/declarative"
	"golang.org/x/sys/windows"
)

// advOption — один вариант значения в выпадающем списке.
type advOption struct {
	name  string // подпись варианта
	value string // записываемое значение convar
}

// advSetting — одна расширенная настройка.
type advSetting struct {
	id    string      // имя convar в cfg/client.cfg
	alias string      // второе имя пары «старое/новое» (пишется тем же значением)
	label string      // подпись в интерфейсе
	group int         // 1 отсечение, 2 кэш теней, 3 эффекты, 4 рендер, 5 рельеф/память
	opts  []advOption // варианты значений
}

var advSettings = []advSetting{
	// ---------------- 1. отсечение объектов
	{id: "culling.entitymaxdist", label: "Дистанция видимости объектов, м", group: 1, opts: []advOption{
		{"1500 — консервативно", "1500"}, {"3000 — умеренно", "3000"}, {"5000 — оптимизация", "5000"}, {"8000 — далеко", "8000"}, {"10000 — максимум", "10000"}}},
	{id: "culling.entityminculldist", label: "Мин. дистанция отсечения объектов", group: 1, opts: []advOption{
		{"10", "10"}, {"15 — оптимизация", "15"}, {"30", "30"}, {"50", "50"}}},
	{id: "culling.entityminshadowculldist", label: "Мин. дистанция отсечения теней", group: 1, opts: []advOption{
		{"5 — оптимизация", "5"}, {"15", "15"}, {"30", "30"}}},
	{id: "culling.entityupdaterate", label: "Частота обновления отсечения", group: 1, opts: []advOption{
		{"2 — чаще, дороже", "2"}, {"5 — оптимизация", "5"}, {"10 — реже, дешевле", "10"}}},
	{id: "culling.env", label: "Отсечение окружения", group: 1, opts: []advOption{
		{"Вкл — оптимизация", "true"}, {"Выкл — декор вдали не прятать", "false"}}},
	{id: "culling.envmindist", label: "Мин. дистанция отсечения окружения", group: 1, opts: []advOption{
		{"10 — оптимизация", "10"}, {"25", "25"}, {"50", "50"}}},
	{id: "culling.safemode", label: "Безопасный режим отсечения", group: 1, opts: []advOption{
		{"Выкл — оптимизация", "false"}, {"Вкл — если объекты исчезают", "true"}}},

	// ---------------- 2. отсечение игроков
	{id: "playercull.enabled", label: "Отсечение игроков", group: 2, opts: []advOption{
		{"Вкл — оптимизация", "true"}, {"Выкл — видно всех в зоне прорисовки", "false"}}},
	{id: "playercull.maxplayerdist", label: "Дистанция отсечения игроков, м", group: 2, opts: []advOption{
		{"2000", "2000"}, {"3000", "3000"}, {"5000 — оптимизация", "5000"}, {"10000", "10000"}}},
	{id: "playercull.maxsleeperdist", label: "Дистанция отсечения спящих, м", group: 2, opts: []advOption{
		{"30 — оптимизация", "30"}, {"60", "60"}, {"100", "100"}}},
	{id: "playercull.minculldist", label: "Мин. дистанция отсечения игроков", group: 2, opts: []advOption{
		{"20 — оптимизация", "20"}, {"40", "40"}, {"60", "60"}}},
	{id: "playercull.updaterate", label: "Частота обновления отсечения игроков", group: 2, opts: []advOption{
		{"2 — чаще, дороже", "2"}, {"5 — оптимизация", "5"}, {"10 — реже, дешевле", "10"}}},
	{id: "playercull.visquality", label: "Качество видимости игроков", group: 2, opts: []advOption{
		{"0 — быстро", "0"}, {"1", "1"}, {"2 — оптимизация", "2"}, {"3 — качественнее", "3"}}},

	// ---------------- 3. кэш теней
	{id: "shadowcaching.enabled", label: "Кэш теней", group: 3, opts: []advOption{
		{"Выкл — оптимизация", "false"}, {"Вкл — меньше мерцания теней", "true"}}},
	{id: "shadowcaching.enabledistancebasedframerates", label: "Кэш: частота по дистанции", group: 3, opts: []advOption{
		{"Вкл — оптимизация", "true"}, {"Выкл", "false"}}},
	{id: "shadowcaching.enableframeratelimiting", label: "Кэш: лимит частоты обновления", group: 3, opts: []advOption{
		{"Вкл — оптимизация", "true"}, {"Выкл", "false"}}},
	{id: "shadowcaching.maxframeratedistance", label: "Кэш: граница макс. частоты", group: 3, opts: []advOption{
		{"0.05", "0.05"}, {"0.1 — оптимизация", "0.1"}, {"0.2", "0.2"}}},
	{id: "shadowcaching.minframeratedistance", label: "Кэш: граница мин. частоты", group: 3, opts: []advOption{
		{"5", "5"}, {"10 — оптимизация", "10"}, {"20", "20"}}},
	{id: "shadowcaching.updatemaxframerate", label: "Кэш: макс. частота, кадров/с", group: 3, opts: []advOption{
		{"30", "30"}, {"60 — оптимизация", "60"}, {"120", "120"}}},
	{id: "shadowcaching.updateminframerate", label: "Кэш: мин. частота, кадров/с", group: 3, opts: []advOption{
		{"10", "10"}, {"15 — оптимизация", "15"}, {"30", "30"}}},

	// ---------------- 4. эффекты и обломки
	{id: "effects.maxgibs", alias: "graphics.maxgibs", label: "Обломки разрушений, макс.", group: 4, opts: []advOption{
		{"0 — выкл, оптимизация", "0"}, {"100", "100"}, {"150", "150"}, {"300", "300"}}},
	{id: "effects.maxgibdist", label: "Дистанция видимости обломков, м", group: 4, opts: []advOption{
		{"50", "50"}, {"150 — оптимизация", "150"}, {"300", "300"}}},
	{id: "effects.mingiblife", label: "Мин. время жизни обломков, с", group: 4, opts: []advOption{
		{"0 — оптимизация", "0"}, {"5", "5"}}},
	{id: "effects.maxgiblife", label: "Макс. время жизни обломков, с", group: 4, opts: []advOption{
		{"0 — оптимизация", "0"}, {"10", "10"}, {"30", "30"}}},
	{id: "strobelight.forceoff", label: "Стробо-эффекты принудительно выкл", group: 4, opts: []advOption{
		{"Вкл — оптимизация", "true"}, {"Выкл", "false"}}},
	{id: "sss.halfres", label: "Рассеивание (sss) в полразмера", group: 4, opts: []advOption{
		{"Вкл — оптимизация", "true"}, {"Выкл — качественнее", "false"}}},
	{id: "sss.quality", label: "Качество рассеивания (sss)", group: 4, opts: []advOption{
		{"0 — оптимизация", "0"}, {"1", "1"}, {"2", "2"}}},
	{id: "sss.scale", label: "Масштаб рассеивания (sss)", group: 4, opts: []advOption{
		{"0 — выкл", "0"}, {"1 — оптимизация", "1"}, {"2", "2"}}},

	// ---------------- 5. рендер и инстансинг
	{id: "render.instanced_rendering", label: "Инстансинг рендера", group: 5, opts: []advOption{
		{"0 — выкл, оптимизация", "0"}, {"1 — вкл", "1"}}},
	{id: "render.instancing_render_distance", label: "Дистанция инстансинга, м", group: 5, opts: []advOption{
		{"400", "400"}, {"700 — оптимизация", "700"}, {"1000", "1000"}}},
	{id: "indirect_instancing.enabled", label: "Косвенный инстансинг", group: 5, opts: []advOption{
		{"Выкл — оптимизация", "false"}, {"Вкл", "true"}}},
	{id: "graphics.collapserenderers", label: "Свёртывание рендереров", group: 5, opts: []advOption{
		{"Вкл — оптимизация", "true"}, {"Выкл", "false"}}},
	{id: "graphics.viewmodeldepth", label: "Предметы в руках: глубина сцены", group: 5, opts: []advOption{
		{"Вкл — не светятся сквозь стены", "true"}, {"Выкл — быстрее", "false"}}},
	{id: "graphics.reflexmode", label: "NVIDIA Reflex", group: 5, opts: []advOption{
		{"0 — выкл", "0"}, {"1 — вкл, оптимизация", "1"}, {"2 — Boost", "2"}}},
	{id: "graphics.reflexintervalus", label: "Reflex: интервал, мкс (0 — авто)", group: 5, opts: []advOption{
		{"0 — авто, оптимизация", "0"}, {"1000", "1000"}, {"2000", "2000"}}},
	{id: "graphicssettings.pixellightcount", label: "Точечные источники света, кол-во", group: 5, opts: []advOption{
		{"2 — быстрее", "2"}, {"5 — оптимизация", "5"}, {"8", "8"}}},
	{id: "graphicssettings.billboardsfacecameraposition", label: "Биллборды лицом к камере", group: 5, opts: []advOption{
		{"Выкл — оптимизация", "false"}, {"Вкл", "true"}}},

	// ---------------- 6. рельеф, трава, память, анимации
	{id: "terrain.geometryclipmaps", label: "Геометрия рельефа (clipmaps)", group: 6, opts: []advOption{
		{"Вкл — оптимизация", "true"}, {"Выкл", "false"}}},
	{id: "grass.refresh_budget", label: "Бюджет обновления травы", group: 6, opts: []advOption{
		{"0.15 — дешевле", "0.15"}, {"0.3 — оптимизация", "0.3"}, {"0.6", "0.6"}}},
	{id: "lod.grid_refresh_budget", label: "Бюджет обновления LOD", group: 6, opts: []advOption{
		{"0.05 — дешевле", "0.05"}, {"0.1 — оптимизация", "0.1"}, {"0.2", "0.2"}}},
	{id: "mesh.reducebonecountonlowlod", label: "Упрощение костей на дальних LOD", group: 6, opts: []advOption{
		{"Вкл — оптимизация", "true"}, {"Выкл", "false"}}},
	{id: "gc.buffer", label: "Буфер сборщика мусора, МБ", group: 6, opts: []advOption{
		{"987 — экономия ОЗУ", "987"}, {"1325 — оптимизация", "1325"}, {"1658 — меньше фризов", "1658"}}},
	{id: "player.footik", label: "Анимация ступней (foot IK)", group: 6, opts: []advOption{
		{"Выкл — оптимизация", "false"}, {"Вкл", "true"}}},
	{id: "player.footikdistance", label: "Дистанция foot IK, м", group: 6, opts: []advOption{
		{"0 — выкл", "0"}, {"30 — оптимизация", "30"}, {"60", "60"}}},
	{id: "player.footikrate", label: "Частота foot IK", group: 6, opts: []advOption{
		{"0.05 — дешевле", "0.05"}, {"0.1 — оптимизация", "0.1"}, {"0.2", "0.2"}}},
	{id: "player.cold_breath", label: "Пар изо рта на холоде", group: 6, opts: []advOption{
		{"Выкл — оптимизация", "false"}, {"Вкл", "true"}}},
}

// advHint — подсказка внизу каждой вкладки.
var advHints = map[int]string{
	1: "Объекты дальше указанной дистанции прячутся: ниже нагрузка, но возможен «поп-ин». 5000 — значение из конфига оптимизации.",
	2: "Прячет дальних игроков и спящих: заметно дешевле для процессора. Выключай, только если видны пропадания.",
	3: "Дальние тени обновляются реже ближних: экономит видеокарту почти без видимой разницы.",
	4: "Обломки разрушений, стробо-эффекты и рассеивание (sss) — в меню игры их нет.",
	5: "Инстансинг, NVIDIA Reflex, глубина предметов в руках и точечный свет — тонкие параметры рендера.",
	6: "Рельеф, обновление травы/LOD, буфер сборщика мусора (меньше фризов при 16+ ГБ ОЗУ) и анимации ног.",
}

// advRef — связь настройки с её ComboBox и списком значений.
type advRef struct {
	cb     *walk.ComboBox
	values []string // value варианта = values[CurrentIndex]
}

// advCfgPath — путь к cfg/client.cfg в папке игры.
func advCfgPath(gameDir string) string {
	return filepath.Join(gameDir, "cfg", "client.cfg")
}

// readCfgMap — разбор cfg/client.cfg в карту «convar → значение».
func readCfgMap(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := make(map[string]string)
	for _, ln := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") {
			continue
		}
		sp := strings.IndexAny(t, " \t")
		if sp < 0 {
			m[t] = ""
			continue
		}
		m[t[:sp]] = strings.TrimSpace(t[sp:])
	}
	return m, nil
}

// writeAdvCfg — вписать новые значения в cfg/client.cfg, сохранив остальные
// строки как были (порядок, чужие параметры); отсутствующие пары дописываются
// в конец. set — карта «convar (или алиас) → новое значение».
func writeAdvCfg(path string, set map[string]string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	seen := make(map[string]bool, len(set))
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") {
			continue
		}
		sp := strings.IndexAny(t, " \t")
		if sp < 0 {
			continue
		}
		key := t[:sp]
		if v, ok := set[key]; ok {
			lines[i] = key + " " + v
			seen[key] = true
		}
	}
	var b strings.Builder
	for _, ln := range lines {
		b.WriteString(ln)
		b.WriteString("\n")
	}
	for _, s := range advSettings {
		for _, key := range []string{s.id, s.alias} {
			if key != "" && set[key] != "" && !seen[key] {
				b.WriteString(key + " " + set[key] + "\n")
				seen[key] = true
			}
		}
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// isGameRunning — запущен ли RustClient.exe (чтобы честно предупредить,
// что изменения вступят в силу только после перезапуска игры).
func isGameRunning() bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return false
	}
	for {
		if strings.EqualFold(windows.UTF16ToString(pe.ExeFile[:]), "rustclient.exe") {
			return true
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			return false
		}
	}
}

// advCurrentValue — текущее значение настройки с учётом алиаса.
func advCurrentValue(s *advSetting, m map[string]string) string {
	if v, ok := m[s.id]; ok {
		return v
	}
	if s.alias != "" {
		if v, ok := m[s.alias]; ok {
			return v
		}
	}
	return ""
}

// advGrid — сетка «подпись — комбобокс» (две пары в строке) для вкладки group.
// Текущее значение из файла показывается выбранным вариантом; если оно не из
// списка — дописывается первым с пометкой «как в файле».
func advGrid(group int, refs []advRef, m map[string]string, onChanged func()) dec.Composite {
	kids := make([]dec.Widget, 0, 8)
	for i := range advSettings {
		s := &advSettings[i]
		if s.group != group {
			continue
		}
		ref := &refs[i]
		names := make([]string, 0, len(s.opts)+1)
		values := make([]string, 0, len(s.opts)+1)
		idx := -1
		cur := advCurrentValue(s, m)
		if cur != "" {
			names = append(names, "«"+cur+"» — как в файле")
			values = append(values, cur)
			idx = 0
		}
		for _, o := range s.opts {
			names = append(names, o.name)
			values = append(values, o.value)
			if o.value == cur {
				idx = len(values) - 1
			}
		}
		ref.values = values
		kids = append(kids,
			dec.Label{Text: s.label, TextColor: colText},
			dec.ComboBox{AssignTo: &ref.cb, Model: names, CurrentIndex: idx, OnCurrentIndexChanged: onChanged},
		)
	}
	return dec.Composite{Layout: dec.Grid{Columns: 4, Spacing: 4}, Children: kids}
}

// openAdvancedSettings — диалог расширенных настроек (чего нет в меню игры).
// Каждое изменение комбобокса сразу пишется в cfg/client.cfg: карта текущих
// значений сравнивается с файлом, и пишется только реальная разница — события
// при построении диалога ничего не перезаписывают.
func (a *App) openAdvancedSettings(gameDir string) {
	gameDir = strings.TrimSpace(gameDir)
	if gameDir == "" {
		walk.MsgBox(a.mw, "Расширенные настройки", "Сначала укажи папку игры во вкладке НАСТРОЙКИ.", walk.MsgBoxIconWarning)
		return
	}
	cfgPath := advCfgPath(gameDir)
	m, err := readCfgMap(cfgPath)
	if err != nil {
		walk.MsgBox(a.mw, "Расширенные настройки",
			"Не найден cfg\\client.cfg в папке:\n"+gameDir+"\n\nУстанови клиент или проверь папку игры.",
			walk.MsgBoxIconWarning)
		return
	}

	var dlg *walk.Dialog
	var lblSaved *walk.Label
	refs := make([]advRef, len(advSettings))

	// реальное время: любое изменение комбобокса — сразу в файл
	onChanged := func() {
		set := make(map[string]string)
		for i := range refs {
			if refs[i].cb == nil || refs[i].cb.CurrentIndex() < 0 {
				continue
			}
			s := &advSettings[i]
			v := refs[i].values[refs[i].cb.CurrentIndex()]
			if v != advCurrentValue(s, m) {
				set[s.id] = v
				if s.alias != "" {
					set[s.alias] = v
				}
			}
		}
		if len(set) == 0 {
			return // события при построении — значения ещё не менялись
		}
		if werr := writeAdvCfg(cfgPath, set); werr != nil {
			lblSaved.SetText("Не удалось записать cfg\\client.cfg: " + werr.Error())
			lblSaved.SetTextColor(colBad)
			return
		}
		for k, v := range set {
			m[k] = v
		}
		// статус — по последней паре (map обходится в случайном порядке,
		// поэтому просто показываем первую попавшуюся свежую запись)
		for k, v := range set {
			lblSaved.SetText("Сохранено в cfg\\client.cfg: " + k + " = " + v)
			break
		}
		lblSaved.SetTextColor(colOk)
	}

	// страница вкладки: тёмный фон задаётся явным композитом — фон самой
	// TabPage в walk рисуется темой и может остаться светлым
	page := func(group int, title string) dec.TabPage {
		return dec.TabPage{
			Title:  title,
			Layout: dec.VBox{MarginsZero: true, Spacing: 0},
			Children: []dec.Widget{
				dec.Composite{
					Background: dB(colSide),
					Layout:     dec.VBox{Margins: dec.Margins{Left: 10, Right: 10, Top: 8, Bottom: 8}, Spacing: 6},
					Children: []dec.Widget{
						advGrid(group, refs, m, onChanged),
						dec.VSpacer{StretchFactor: 1},
						dec.Label{Text: advHints[group], TextColor: colTextDim, Font: fontSubtitle},
					},
				},
			},
		}
	}

	_, runErr := (dec.Dialog{
		AssignTo:   &dlg,
		Title:      "Расширенные настройки — только то, чего нет в игре",
		Background: dB(colSide),
		MinSize:    dec.Size{Width: 800, Height: 600},
		Layout:     dec.VBox{Margins: dec.Margins{Left: 12, Right: 12, Top: 10, Bottom: 10}, Spacing: 6},
		Children: []dec.Widget{
			dec.Label{Text: "Эти параметры отсутствуют в меню настроек игры (ESC) — обычно их правят через консоль F1.", TextColor: colText},
			dec.Label{Text: "Каждое изменение сразу записывается в cfg\\client.cfg и применится при следующем запуске игры.", TextColor: colTextDim, Font: fontSubtitle},
			dec.Label{Text: "Игра сейчас запущена — закрой её, чтобы значения гарантированно подхватились при следующем запуске.",
				TextColor: colBad, Font: fontSubtitle, Visible: isGameRunning()},
			dec.TabWidget{
				Pages: []dec.TabPage{
					page(1, "Отсечение объектов"),
					page(2, "Игроки"),
					page(3, "Кэш теней"),
					page(4, "Эффекты"),
					page(5, "Рендер"),
					page(6, "Рельеф и память"),
				},
			},
			dec.Composite{
				Layout: dec.HBox{MarginsZero: true, Spacing: 8},
				Children: []dec.Widget{
					dec.Label{AssignTo: &lblSaved, Text: "", TextColor: colOk},
					dec.HSpacer{},
					dec.PushButton{Text: "Закрыть", MinSize: dec.Size{Width: 90}, OnClicked: func() { dlg.Cancel() }},
				},
			},
		},
	}).Run(a.mw)
	if runErr != nil {
		return
	}
}
