// Package a2s: опрос игровых серверов по протоколу Source (A2S_INFO)
// и разбор списка серверов в JSON. Пакет не зависит от GUI, поэтому
// тестируется на любой ОС.
package a2s

import (
        "encoding/json"
        "errors"
        "fmt"
        "io"
        "net"
        "net/http"
        "strconv"
        "time"
)

type Server struct {
        Name string `json:"name"`
        Host string `json:"host"`
        Port int    `json:"port"`
}

type ServerInfo struct {
        Online  bool
        Name    string
        Map     string
        Players int // -1 = неизвестно
        Max     int
        PingMs  int
}

// ---------------------------------------------------------------- A2S

func cstring(b []byte, pos int) (string, int) {
        if pos < 0 || pos >= len(b) {
                return "", len(b)
        }
        end := pos
        for end < len(b) && b[end] != 0 {
                end++
        }
        return string(b[pos:end]), end + 1
}

// ParseInfoI разбирает ответ A2S_INFO формата 'I' (Source).
// data[0] = protocol, затем name, map, folder, game, appid(2 байта), players, max, bots...
func ParseInfoI(data []byte, ping time.Duration) (*ServerInfo, error) {
        if len(data) < 8 {
                return nil, errors.New("короткий ответ")
        }
        pos := 1
        info := &ServerInfo{Online: true, Players: -1, Max: -1, PingMs: int(ping.Milliseconds())}
        var s string
        if s, pos = cstring(data, pos); pos > 0 {
                info.Name = s
        }
        if s, pos = cstring(data, pos); pos > 0 {
                info.Map = s
        }
        if _, pos = cstring(data, pos); pos <= 0 { // folder
                return info, nil
        }
        if _, pos = cstring(data, pos); pos <= 0 { // game
                return info, nil
        }
        pos += 2 // appid
        if pos+1 < len(data) {
                info.Players = int(data[pos])
                info.Max = int(data[pos+1])
        }
        return info, nil
}

// ParseInfoM разбирает старый (GoldSrc) формат 'm'.
func ParseInfoM(data []byte, ping time.Duration) (*ServerInfo, error) {
        if len(data) < 6 {
                return nil, errors.New("короткий ответ")
        }
        pos := 0
        info := &ServerInfo{Online: true, Players: -1, Max: -1, PingMs: int(ping.Milliseconds())}
        if _, pos = cstring(data, pos); pos <= 0 { // address
                return info, nil
        }
        var s string
        if s, pos = cstring(data, pos); pos > 0 {
                info.Name = s
        }
        if s, pos = cstring(data, pos); pos > 0 {
                info.Map = s
        }
        if _, pos = cstring(data, pos); pos <= 0 { // folder
                return info, nil
        }
        if _, pos = cstring(data, pos); pos <= 0 { // game
                return info, nil
        }
        if pos+1 < len(data) {
                info.Players = int(data[pos])
                info.Max = int(data[pos+1])
        }
        return info, nil
}

// QueryA2S опрашивает сервер по протоколу Source (A2S_INFO) с обработкой challenge.
func QueryA2S(host string, port int, timeout time.Duration) (*ServerInfo, error) {
        addr := net.JoinHostPort(host, strconv.Itoa(port))
        start := time.Now()
        conn, err := net.DialTimeout("udp", addr, timeout)
        if err != nil {
                return nil, err
        }
        defer conn.Close()
        _ = conn.SetDeadline(time.Now().Add(timeout))

        query := append([]byte{0xFF, 0xFF, 0xFF, 0xFF, 'T'}, []byte("Source Engine Query")...)
        query = append(query, 0)

        send := func(challenge []byte) error {
                payload := query
                if challenge != nil {
                        payload = append(append([]byte{}, query...), challenge...)
                }
                _, err := conn.Write(payload)
                return err
        }

        var challenge []byte
        for attempt := 0; attempt < 3; attempt++ {
                if err := send(challenge); err != nil {
                        return nil, err
                }
                buf := make([]byte, 65535)
                n, rerr := conn.Read(buf)
                if rerr != nil {
                        return nil, rerr
                }
                if n < 9 {
                        return nil, errors.New("короткий пакет")
                }
                // многопакетный ответ (split): сервер жив, детали не разбираем
                if buf[0] == 0xFE && buf[1] == 0xFF && buf[2] == 0xFF && buf[3] == 0xFF {
                        return &ServerInfo{Online: true, Players: -1, Max: -1,
                                PingMs: int(time.Since(start).Milliseconds())}, nil
                }
                if !(buf[0] == 0xFF && buf[1] == 0xFF && buf[2] == 0xFF && buf[3] == 0xFF) {
                        return nil, errors.New("неверный заголовок")
                }
                switch buf[4] {
                case 'A': // challenge, переспрашиваем
                        challenge = append([]byte{}, buf[5:9]...)
                        continue
                case 'I':
                        return ParseInfoI(buf[5:n], time.Since(start))
                case 'm':
                        return ParseInfoM(buf[5:n], time.Since(start))
                default:
                        return nil, fmt.Errorf("неожиданный тип ответа %q", buf[4])
                }
        }
        return nil, errors.New("сервер не дал ответ")
}

// ---------------------------------------------------------------- JSON конфига

// Config — то, что админ выкладывает на сервер как servers.json. Это «пульт
// управления» лаунчером: список серверов, ссылка на архив клиента, метка
// версии и объявления. Все поля, кроме servers, необязательны. При переезде
// на хостинг админ правит только этот файл — игрокам ничего не пересылается.
type Config struct {
        Servers         []Server `json:"servers"`
        DownloadURL     string   `json:"downloadUrl"`
        Notice          string   `json:"notice"`
        ClientVersion   string   `json:"clientVersion"`
        Discord         string   `json:"discord"`         // ссылка на Discord (пусто = кнопка-заглушка)
        Telegram        string   `json:"telegram"`        // ссылка на Telegram (пусто = кнопка-заглушка)
        NewsURL         string   `json:"newsUrl"`         // свой URL news.json (пусто = вшитый GitHub)
        LauncherURL     string   `json:"launcherUrl"`     // новый exe лаунчера (самообновление)
        LauncherVersion string   `json:"launcherVersion"` // метка версии лаунчера (≠ сборке = есть апдейт)
}

// ParseConfig принимает либо {"servers":[...],"downloadUrl":...}, либо просто [...].
func ParseConfig(data []byte) (Config, error) {
        var cfg Config
        if err := json.Unmarshal(data, &cfg); err == nil && len(cfg.Servers) > 0 {
                return cfg, nil
        }
        var arr []Server
        if err := json.Unmarshal(data, &arr); err == nil && len(arr) > 0 {
                return Config{Servers: arr}, nil
        }
        return Config{}, errors.New("не удалось разобрать конфиг: нет списка серверов")
}

// ParseServers — обёртка для совместимости.
func ParseServers(data []byte) ([]Server, error) {
        cfg, err := ParseConfig(data)
        if err != nil {
                return nil, err
        }
        return cfg.Servers, nil
}

// FetchConfig скачивает конфиг (серверы + ссылка на клиент + объявления) по URL.
func FetchConfig(url string) (Config, bool) {
        if url == "" {
                return Config{}, false
        }
        client := &http.Client{Timeout: 6 * time.Second}
        resp, err := client.Get(url)
        if err != nil {
                return Config{}, false
        }
        defer resp.Body.Close()
        if resp.StatusCode != http.StatusOK {
                return Config{}, false
        }
        data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
        if err != nil {
                return Config{}, false
        }
        cfg, err := ParseConfig(data)
        if err != nil {
                return Config{}, false
        }
        return cfg, true
}

// ---------------------------------------------------------------- новости

// NewsItem — одна новость из news.json, который админ правит на GitHub:
// {"news":[{"date":"04.12","title":"...","text":"..."}]}. Достаточно отредактировать
// файл в репозитории — лаунчер подхватит его в течение минуты, exe пересылать не нужно.
type NewsItem struct {
        Date  string `json:"date"`
        Title string `json:"title"`
        Text  string `json:"text"`
}

// ParseNews принимает либо {"news":[...]}, либо просто массив [...].
func ParseNews(data []byte) ([]NewsItem, error) {
        var wrapped struct {
                News []NewsItem `json:"news"`
        }
        if err := json.Unmarshal(data, &wrapped); err == nil && wrapped.News != nil {
                return wrapped.News, nil
        }
        var arr []NewsItem
        if err := json.Unmarshal(data, &arr); err == nil && arr != nil {
                return arr, nil
        }
        return nil, errors.New("не удалось разобрать news.json")
}

// FetchNews скачивает новости по URL. ok=false — файла нет/недоступен (лаунчер
// покажет последнее скачанное или запасной текст).
func FetchNews(url string) ([]NewsItem, bool) {
        if url == "" {
                return nil, false
        }
        client := &http.Client{Timeout: 6 * time.Second}
        resp, err := client.Get(url)
        if err != nil {
                return nil, false
        }
        defer resp.Body.Close()
        if resp.StatusCode != http.StatusOK {
                return Config{}, false
        }
        data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
        if err != nil {
                return nil, false
        }
        items, err := ParseNews(data)
        if err != nil {
                return nil, false
        }
        return items, true
}
