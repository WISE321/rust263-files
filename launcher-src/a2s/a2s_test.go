package a2s

import (
	"strings"
	"testing"
	"time"
)

// Собирает фиктивный ответ A2S_INFO 'I' как отдаёт настоящий Source-сервер.
func fakeInfoI(name, m string, players, max byte) []byte {
	b := []byte{17} // protocol
	b = append(b, name...)
	b = append(b, 0)
	b = append(b, m...)
	b = append(b, 0)
	b = append(b, "rust"...)
	b = append(b, 0)
	b = append(b, "Rust"...)
	b = append(b, 0)
	b = append(b, 0xEA, 0x62) // appid 252490 (little endian)
	b = append(b, players, max, 0 /*bots*/, 'd', 'l', 0 /*vac*/)
	b = append(b, "1.0"...)
	b = append(b, 0)
	return b
}

func TestParseInfoI(t *testing.T) {
	data := fakeInfoI("Rust 263 Private", "Procedural Map", 3, 20)
	info, err := ParseInfoI(data, 42*time.Millisecond)
	if err != nil {
		t.Fatalf("ошибка парсинга: %v", err)
	}
	if info.Name != "Rust 263 Private" {
		t.Errorf("Name = %q", info.Name)
	}
	if info.Map != "Procedural Map" {
		t.Errorf("Map = %q", info.Map)
	}
	if info.Players != 3 || info.Max != 20 {
		t.Errorf("Players/Max = %d/%d", info.Players, info.Max)
	}
	if !info.Online || info.PingMs != 42 {
		t.Errorf("Online/Ping = %v/%d", info.Online, info.PingMs)
	}
}

func TestParseInfoM(t *testing.T) {
	b := []byte("1.2.3.4:28015\x00")
	b = append(b, "Old Server\x00"...)
	b = append(b, "map1\x00"...)
	b = append(b, "rust\x00"...)
	b = append(b, "game\x00"...)
	b = append(b, 7, 100)
	info, err := ParseInfoM(b, 5*time.Millisecond)
	if err != nil {
		t.Fatalf("ошибка парсинга: %v", err)
	}
	if info.Name != "Old Server" || info.Map != "map1" || info.Players != 7 || info.Max != 100 {
		t.Errorf("результат: %+v", info)
	}
}

func TestParseServersObject(t *testing.T) {
	data := []byte(`{"servers":[{"name":"A","host":"1.2.3.4","port":28015}]}`)
	srv, err := ParseServers(data)
	if err != nil || len(srv) != 1 || srv[0].Host != "1.2.3.4" || srv[0].Port != 28015 {
		t.Errorf("srv=%+v err=%v", srv, err)
	}
}

func TestParseServersArray(t *testing.T) {
	data := []byte(`[{"name":"B","host":"5.6.7.8","port":28016}]`)
	srv, err := ParseServers(data)
	if err != nil || len(srv) != 1 || srv[0].Name != "B" {
		t.Errorf("srv=%+v err=%v", srv, err)
	}
}

func TestParseConfigFull(t *testing.T) {
	data := []byte(`{"servers":[{"name":"A","host":"1.2.3.4","port":28015}],
		"downloadUrl":"http://example.com/client.zip",
		"notice":"Сервер переехал",
		"clientVersion":"2025-01-27",
		"discord":"https://discord.gg/example",
		"telegram":"https://t.me/example"}`)
	cfg, err := ParseConfig(data)
	if err != nil || len(cfg.Servers) != 1 || cfg.Servers[0].Port != 28015 {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
	if cfg.DownloadURL != "http://example.com/client.zip" {
		t.Errorf("DownloadURL = %q", cfg.DownloadURL)
	}
	if cfg.Notice != "Сервер переехал" {
		t.Errorf("Notice = %q", cfg.Notice)
	}
	if cfg.ClientVersion != "2025-01-27" {
		t.Errorf("ClientVersion = %q", cfg.ClientVersion)
	}
	if cfg.Discord != "https://discord.gg/example" {
		t.Errorf("Discord = %q", cfg.Discord)
	}
}

func TestParseConfigGarbage(t *testing.T) {
	if _, err := ParseConfig([]byte(`{"nope": 1}`)); err == nil {
		t.Error("ожидали ошибку на мусорном JSON")
	}
}

func TestParseNewsWrapped(t *testing.T) {
	data := []byte(`{"news":[
		{"date":"04.12","title":"Лаунчер обновлён","text":"Новый дизайн"},
		{"date":"01.12","title":"Вайп","text":""}
	]}`)
	items, err := ParseNews(data)
	if err != nil || len(items) != 2 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	if items[0].Title != "Лаунчер обновлён" || items[0].Date != "04.12" {
		t.Errorf("items[0] = %+v", items[0])
	}
}

func TestParseNewsArray(t *testing.T) {
	data := []byte(`[{"title":"Тест"}]`)
	items, err := ParseNews(data)
	if err != nil || len(items) != 1 || items[0].Title != "Тест" {
		t.Errorf("items=%+v err=%v", items, err)
	}
}

func TestParseNewsEmpty(t *testing.T) {
	items, err := ParseNews([]byte(`{"news":[]}`))
	if err != nil || len(items) != 0 {
		t.Errorf("пустой массив должен быть валидным: items=%+v err=%v", items, err)
	}
	if _, err := ParseNews([]byte(`мусор`)); err == nil {
		t.Error("ожидали ошибку на мусорном news.json")
	}
}

func TestMirrorURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://raw.githubusercontent.com/WISE321/rust263-files/main/servers.json",
			"https://cdn.jsdelivr.net/gh/WISE321/rust263-files@main/servers.json"},
		{"https://raw.githubusercontent.com/WISE321/rust263-files/main/Rust263Launcher.exe?nocache=1",
			"https://cdn.jsdelivr.net/gh/WISE321/rust263-files@main/Rust263Launcher.exe"},
		{"https://raw.githubusercontent.com/USER/re-p.o/dev/dir/file.txt",
			"https://cdn.jsdelivr.net/gh/USER/re-p.o@dev/dir/file.txt"},
		{"https://example.com/file.zip", ""},
		{"https://cdn.jsdelivr.net/gh/u/r@main/f.json", ""},
		{"https://raw.githubusercontent.com/only/two/", ""},
	}
	for _, c := range cases {
		if got := MirrorURL(c.in); got != c.want {
			t.Errorf("MirrorURL(%q) = %q, нужно %q", c.in, got, c.want)
		}
	}
}

func TestCacheBustURL(t *testing.T) {
	raw := "https://raw.githubusercontent.com/u/r/main/f.json"
	if got := cacheBustURL(raw); !strings.HasPrefix(got, raw+"?nocache=") {
		t.Errorf("cacheBustURL(%q) = %q — нет cache-buster", raw, got)
	}
	withQ := "https://raw.githubusercontent.com/u/r/main/f.json?x=1"
	if got := cacheBustURL(withQ); got != withQ {
		t.Errorf("ссылка с параметрами не должна меняться: %q", got)
	}
	other := "https://cdn.jsdelivr.net/gh/u/r@main/f.json"
	if got := cacheBustURL(other); got != other {
		t.Errorf("не raw — не трогаем: %q", got)
	}
}
