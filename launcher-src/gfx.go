package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ---------------------------------------------------------------- пресеты графики

// gfxPresets — «настройки как в современном Rust» для слабых ПК: три пресета
// (низкий = максимум FPS, средний = баланс, высокий = красота). Значения —
// документированные convars клиента Rust, которые игра сама пишет в
// cfg/client.cfg. Клиент игнорирует неизвестные его сборке convars (строка в
// консоли), поэтому пресет безопасен на любой версии. Персональные настройки
// (чувствительность, звук, бинды) не входят в список и не трогаются.
var gfxPresets = map[string]map[string]string{}

// gfxTable — convar и значения по пресетам: low / medium / high.
var gfxTable = []struct {
	convar string
	low    string
	medium string
	high   string
}{
	// дальность и LOD
	{"graphics.drawdistance", "1500", "2000", "2500"},
	{"graphics.lodbias", "0.5", "1", "2"},
	{"graphics.hlod", "true", "true", "true"},
	{"mesh.quality", "50", "100", "200"},
	{"tree.quality", "50", "100", "200"},
	{"tree.meshes", "25", "50", "100"},
	{"terrain.quality", "25", "50", "100"},
	{"graphicssettings.enablelodcrossfade", "false", "true", "true"},
	// тени
	{"graphics.shadowmode", "1", "2", "4"},
	{"graphics.shadowlights", "1", "1", "3"},
	{"graphics.aggressiveshadowlod", "true", "true", "false"},
	{"graphics.aggressiveshadowlodwearable", "true", "true", "false"},
	{"graphics.impostorshadows", "false", "false", "true"},
	{"graphics.contactshadows", "false", "false", "true"},
	// постобработка
	{"effects.antialiasing", "1", "2", "2"},
	{"effects.ao", "false", "true", "true"},
	{"effects.bloom", "false", "false", "true"},
	{"effects.shafts", "false", "false", "true"},
	{"effects.lensdirt", "false", "false", "false"},
	{"effects.motionblur", "false", "false", "false"},
	{"effects.vignet", "false", "false", "false"},
	{"effects.sharpen", "false", "true", "true"},
	{"effects.hurtoverlay", "false", "false", "false"},
	{"effects.otherplayerslightflares", "false", "false", "false"},
	{"graphics.dof", "false", "false", "false"},
	{"graphics.parallax", "0", "1", "2"},
	{"sss.enabled", "false", "false", "true"},
	{"reflection.planarreflections", "false", "false", "false"},
	{"graphics.renderscale", "1", "1", "1"},
	// частицы, трава, декор
	{"particle.quality", "25", "75", "100"},
	{"graphicssettings.softparticles", "false", "true", "true"},
	{"graphicssettings.particleraycastbudget", "256", "1024", "1024"},
	{"effects.maxgibs", "0", "1", "1"},
	{"effects.creationeffects", "false", "false", "true"},
	{"grass.quality", "0", "50", "100"},
	{"grass.distance", "0", "80", "100"},
	{"grass.displacement", "false", "true", "true"},
	{"decor.quality", "0", "50", "100"},
	// вода
	{"water.quality", "0", "1", "2"},
	{"water.reflections", "0", "1", "2"},
	// текстуры и задержка
	{"graphicssettings.globaltexturemipmaplimit", "1", "0", "0"},
	{"graphics.af", "8", "16", "16"},
	{"graphics.maxqueuedframes", "1", "1", "1"},
	// своё тело / интерфейс
	{"legs.enablelegs", "false", "true", "true"},
	{"player.footik", "false", "true", "true"},
	{"ui.showinventoryplayer", "false", "true", "true"},
}

// gfxManaged — все convars, которыми управляет лаунчер (чтобы вычищать свои
// старые строки из client.cfg перед записью новых).
var gfxManaged = map[string]bool{}

func init() {
	for _, row := range gfxTable {
		gfxManaged[row.convar] = true
		if gfxPresets["low"] == nil {
			gfxPresets["low"], gfxPresets["medium"], gfxPresets["high"] = map[string]string{}, map[string]string{}, map[string]string{}
		}
		gfxPresets["low"][row.convar] = row.low
		gfxPresets["medium"][row.convar] = row.medium
		gfxPresets["high"][row.convar] = row.high
	}
	gfxManaged["fps.limit"] = true
}

// presetNames — подписи для диалога настроек (порядок = индексы ComboBox).
var presetNames = []string{"Не менять (как в игре)", "Низкая — максимум FPS", "Средняя — баланс", "Высокая — красота"}
var presetKeys = []string{"", "low", "medium", "high"}

var fpsNames = []string{"Не менять", "60", "120", "144", "240", "Без лимита"}
var fpsKeys = []string{"", "60", "120", "144", "240", "0"}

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

// writeClientCfg — записать пресет в cfg/client.cfg папки игры. Читает
// существующий файл, вычищает свои строки (managed) и дописывает новые;
// всё остальное (чувствительность, звук, бинды) остаётся как было.
// Вызывается перед каждым запуском игры: если игра на выходе переписала
// client.cfg своими значениями, пресет всё равно применится.
func (a *App) writeClientCfg() error {
	vals := map[string]string{}
	if p, ok := gfxPresets[a.settings.GraphicsPreset]; ok {
		for k, v := range p {
			vals[k] = v
		}
	}
	if f := a.settings.FpsLimit; f != "" {
		vals["fps.limit"] = f
	}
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
