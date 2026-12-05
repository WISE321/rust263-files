package main

// ВРЕМЕННЫЙ переходный файл: сохраняет имена символов удалённого gfx.go,
// пока в репозиторий приезжают новые main.go/updates.go (настройки графики
// убраны из лаунчера). Тела пустые: никакой логики, никакой записи cfg.
// Удаляется следующим коммитом.

type gfxOption struct {
	name  string
	value string
}

type gfxSetting struct {
	id     string
	cvars  []string
	label  string
	page   int
	low    string
	medium string
	high   string
	opts   []gfxOption
}

var gfxSettings = []gfxSetting{}

func overrideIndex(s gfxSetting, val string) int { return 0 }

func overrideValue(s gfxSetting, idx int) string { return "" }

func overrideNames(s gfxSetting) []string { return nil }

func launchScreenArgs(ov map[string]string) []string { return nil }

func (a *App) gfxStateText() string { return "" }

func (a *App) writeClientCfg() error { return nil }
