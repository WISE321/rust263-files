package main

import (
        "archive/zip"
        "bytes"
        "encoding/json"
        "errors"
        "fmt"
        "io"
        "net/http"
        "net/url"
        "os"
        "path/filepath"
        "regexp"
        "strconv"
        "strings"
        "sync"
        "sync/atomic"
        "time"

        "github.com/nwaples/rardecode/v2"

        "github.com/lxn/walk"
        dec "github.com/lxn/walk/declarative"
)

// ---------------------------------------------------------------- скачивание

var errCancelled = errors.New("загрузка отменена")

func humanGB(b float64) string {
        return fmt.Sprintf("%.1f ГБ", b/1024/1024/1024)
}

// humanMB — размер патч-пакета для диалога обновления (сотни МБ, не ГБ).
func humanMB(b float64) string {
        if b >= 1024*1024*1024 {
                return humanGB(b)
        }
        return fmt.Sprintf("%.0f МБ", b/1024/1024)
}

func (a *App) startDownload() {
        if !atomic.CompareAndSwapInt32(&a.busy, 0, 1) {
                return
        }
        // Вся подготовка (запрос манифеста, вопросы игроку, скачивание) идёт в
        // отдельной горутине: сеть не должна замораживать окно. busy держится
        // до конца скачивания — кнопки ИГРАТЬ/СКАЧАТЬ блокируются корректно.
        go func() {
                defer atomic.StoreInt32(&a.busy, 0)
                url := a.effectiveDownloadURL()
                version := a.effectiveVersion()
                dir := a.settings.GameDir
                if dir == "" {
                        dir = `C:\Rust263`
                }

                // Новая схема: манифест клиента (части + SHA-256, GitHub Releases).
                // client-manifest.json обновляется workflow сразу после публикации
                // релиза client-* — обновление доходит до игроков при следующем запуске.
                if murl := a.effectiveManifestURL(); murl != "" {
                        if m, ok := fetchClientManifest(murl); ok {
                                ver := m.Version
                                if ver == "" {
                                        ver = version
                                }
                                // Быстрый путь — патч-пакет: у игрока уже стоит клиент ровно той
                                // версии, ОТ которой сделан пакет (update.from), поэтому вместо
                                // полной сборки (~22 ГБ) качаем только изменившиеся файлы.
                                // Папка берётся resolveGameDir(): у «ручных» установок RustClient.exe
                                // может лежать не там, где указано в настройках.
                                updDir := a.resolveGameDir()
                                if upd := m.usableUpdate(); upd != nil {
                                        if local, _ := clientVersionInfo(updDir); local == upd.From {
                                                text := fmt.Sprintf(
                                                        "Доступно обновление клиента %s → %s.\n\n"+
                                                                "Скачается только ОБНОВЛЕНИЕ: %s (полная сборка — %s, её качать не нужно).\n"+
                                                                "Папка клиента: %s\n\nОбновить сейчас?",
                                                        upd.From, ver, humanMB(float64(upd.totalSize())), humanGB(float64(m.totalSize())), updDir)
                                                if walk.MsgBox(a.mw, "Обновление клиента", text, walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) == walk.DlgCmdYes {
                                                        a.cancelDL.Store(false)
                                                        a.setButtons(false)
                                                        a.applyUpdateWorker(m, updDir)
                                                }
                                                return
                                        }
                                }
                                text := fmt.Sprintf("Будет скачан клиент Rust 263 (версия %s): %d частей, %s — и распакован в:\n%s\n\n"+
                                        "Каждая часть проверяется по контрольной сумме. Нужно свободное место на архив и распаковку — они удалятся сами.\n"+
                                        "Требуется Steam и лицензия Rust.\n\nНачать?", ver, len(m.Parts), humanGB(float64(m.totalSize())), dir)
                                if walk.MsgBox(a.mw, "Скачать клиент", text, walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) != walk.DlgCmdYes {
                                        return
                                }
                                a.cancelDL.Store(false)
                                a.setButtons(false)
                                a.downloadManifestWorker(m, dir, version)
                                return
                        }
                }

                // Запасная схема: цельный архив по ссылке downloadUrl (gofile/Яндекс).
                if url == "" {
                        walk.MsgBox(a.mw, "Нет ссылки", "Ссылка на архив клиента не задана (downloadUrl в servers.json).", walk.MsgBoxIconWarning)
                        return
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
                a.downloadWorker(url, dir, version)
        }()
}

func (a *App) downloadWorker(url, dir, version string) {
        defer a.setButtons(true)
        atomic.StoreInt64(&a.dlTotal, 0) // цельный архив — прогресс считается по нему одному
        a.dlLabel = ""
        a.syncStatus("Подготовка...")

        _ = os.MkdirAll(dir, 0o755)
        archivePath := filepath.Join(filepath.Dir(dir), "Rust263_client.download")
        partPath := archivePath + ".part"

        // Источники по очереди: downloadUrl из servers.json, затем зеркала
        // (downloadMirrors из servers.json), затем зашитая ссылка. У части
        // провайдеров gofile целиком недоступен (сброс TCP при TLS-рукопожатии —
        // «connection was forcibly closed by the remote host» со скриншотов
        // игроков): не ответивший источник сменяется следующим автоматически.
        srcs := a.downloadSources(url)
        var lastErr error
        for i, src := range srcs {
                if len(srcs) > 1 {
                        a.syncStatus(fmt.Sprintf("Источник %d из %d…", i+1, len(srcs)))
                }
                retryErr, finalErr := a.tryDownloadSource(src, dir, version, archivePath, partPath)
                if finalErr == nil && retryErr == nil {
                        return // скачано и распаковано
                }
                if finalErr != nil {
                        if errors.Is(finalErr, errCancelled) {
                                a.syncStatus("Загрузка отменена. Прогресс сохранён — продолжится при следующем скачивании.")
                        } else {
                                a.syncStatus("Ошибка: " + finalErr.Error())
                                walk.MsgBox(a.mw, "Ошибка", finalErr.Error(), walk.MsgBoxIconError)
                        }
                        return
                }
                lastErr = retryErr
                a.syncStatus("Источник не отвечает — пробую следующий…")
                if a.cancelDL.Load() {
                        a.syncStatus("Загрузка отменена. Прогресс сохранён — продолжится при следующем скачивании.")
                        return
                }
        }
        // ни один источник не ответил: даём игроку путь вручную
        a.syncStatus("Ошибка скачивания: " + lastErr.Error())
        _ = walk.Clipboard().SetText(srcs[0]) // ссылка в буфере — архив можно скачать в браузере
        walk.MsgBox(a.mw, "Ошибка скачивания",
                "Не удалось скачать архив ни с одного источника:\n"+lastErr.Error()+
                        "\n\nСсылка на архив скопирована в буфер обмена — скачай её в браузере,\nраспакуй архив в папку игры:\n"+dir,
                walk.MsgBoxIconError)
}

// tryDownloadSource — скачать и распаковать с ОДНОГО источника.
// retryErr != nil — источник не подошёл (сеть/страница/не архив), берём
// следующий; finalErr != nil — прекращаем всё (отмена/диск/распаковка).
func (a *App) tryDownloadSource(src, dir, version, archivePath, partPath string) (retryErr, finalErr error) {
        // страница gofile (…/d/ID) — это HTML, напрямую её качать нельзя: если
        // прямую ссылку вытащить не удалось (например, gofile недоступен целиком),
        // сразу переходим к следующему источнику, а не грузим страницу как файл
        if direct, name, ok := resolveGofilePage(src); ok {
                if isSplitRar(name) {
                        return fmt.Errorf("gofile: составной архив (%s) — нужен цельный .rar/.zip", name), nil
                }
                src = direct
        } else if isGofilePage(src) {
                return errors.New("страница gofile не открылась (хостинг недоступен у твоего провайдера)"), nil
        }
        // публичная ссылка Яндекс.Диска → прямая ссылка на файл (доступен у всех
        // российских провайдеров — надёжное зеркало рядом с gofile)
        if direct, ok := resolveYandexPublic(src); ok {
                src = direct
        }
        // gofile требует авторизацию даже для прямых ссылок — нужен гостевой токен
        authToken := ""
        if strings.Contains(src, "gofile.io") {
                a.syncStatus("Авторизация на gofile…")
                authToken = gofileGuestToken()
        }

        // --- фаза 1: скачивание с докачкой и возможностью отмены
        if err := downloadFile(src, archivePath, partPath, a, authToken); err != nil {
                if errors.Is(err, errCancelled) {
                        return nil, err
                }
                return err, nil // сеть/сервер — пробуем следующее зеркало
        }

        // --- фаза 2: распаковка
        if err := a.extractAndFinalize(archivePath, dir, version); err != nil {
                return nil, err // диск/битый архив — зеркала не помогут, стоп
        }
        return nil, nil
}

// extractAndFinalize — распаковка готового архива и финализация установки.
// Общая для обеих схем скачивания: цельный архив по ссылке и части манифеста.
func (a *App) extractAndFinalize(archivePath, dir, version string) error {
        a.mw.Synchronize(func() {
                if a.cancelBtn != nil {
                        a.cancelBtn.SetVisible(false)
                }
        })
        // zip или rar решаем по сигнатуре файла, а не по расширению ссылки
        kind, kerr := sniffArchive(archivePath)
        if kerr != nil {
                os.Remove(archivePath)
                return fmt.Errorf("источник отдал не архив: %v", kerr)
        }
        a.syncStatus("Распаковка (это долго, не закрывайте окно)...")
        a.syncProgress(0)
        var xerr error
        if kind == "zip" {
                xerr = extractZip(archivePath, dir, a)
        } else {
                xerr = extractRar(archivePath, dir, a)
        }
        if xerr != nil {
                return xerr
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
        return nil
}

// isGofilePage — это страница gofile (…/d/ID), а не прямой файл.
func isGofilePage(pageURL string) bool {
        u, err := url.Parse(pageURL)
        return err == nil && strings.Contains(strings.ToLower(u.Host), "gofile.io") && strings.HasPrefix(u.Path, "/d/")
}

// resolveYandexPublic — публичная ссылка Яндекс.Диска (yadi.sk,
// disk.yandex.ru/…) → прямая ссылка на файл через открытое API (без OAuth):
// cloud-api.yandex.net/v1/disk/public/resources/download?public_key=…,
// из ответа берём data.href (downloader.disk.yandex.ru, умеет Range-докачку).
// Яндекс.Диск доступен у всех российских провайдеров — надёжное зеркало,
// когда gofile целиком лежит.
func resolveYandexPublic(pageURL string) (string, bool) {
        u, err := url.Parse(pageURL)
        if err != nil {
                return "", false
        }
        host := strings.ToLower(u.Host)
        switch host {
        case "yadi.sk", "disk.yandex.ru", "yandexdisk.ru":
        default:
                if !strings.HasSuffix(host, ".yadi.sk") && !strings.HasSuffix(host, ".yandex.ru") && !strings.HasSuffix(host, ".yandexdisk.ru") {
                        return "", false
                }
        }
        client := &http.Client{Timeout: 20 * time.Second}
        req, rerr := http.NewRequest("GET",
                "https://cloud-api.yandex.net/v1/disk/public/resources/download?public_key="+url.QueryEscape(pageURL), nil)
        if rerr != nil {
                return "", false
        }
        req.Header.Set("User-Agent", gofileUA)
        req.Header.Set("Accept", "application/json")
        resp, err := client.Do(req)
        if err != nil {
                return "", false
        }
        defer resp.Body.Close()
        var body struct {
                Href string `json:"href"`
        }
        b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
        if json.Unmarshal(b, &body) != nil || body.Href == "" {
                return "", false
        }
        return body.Href, true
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
                                // при скачивании по манифесту прогресс общий по всем частям:
                                // dlBase — уже скачанные части, dlTotal — размер всего клиента
                                doneAll, totAll := written, total
                                if bt := atomic.LoadInt64(&a.dlTotal); bt > 0 {
                                        doneAll = atomic.LoadInt64(&a.dlBase) + written
                                        totAll = bt
                                }
                                pct := 0
                                if totAll > 0 {
                                        pct = int(100 * doneAll / totAll)
                                }
                                a.syncProgress(pct)
                                label := a.dlLabel
                                if label != "" {
                                        label += ": "
                                }
                                a.syncStatus(fmt.Sprintf("%sСкачивание: %s из %s (%d%%)", label, humanGB(float64(doneAll)), humanGB(float64(totAll)), pct))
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
        // Закрыть файл ДО переименования: defer срабатывает уже после return, и
        // os.Rename выполнялся с ещё открытым дескриптором — Windows отвечала
        // «The process cannot access the file because it is being used by another
        // process» (скриншот игрока: rename …download.part → …download), и все
        // скачанные гигабайты пропадали. Повторы — против антивируса: Defender
        // держит свежескачанный файл открытым ещё несколько секунд.
        if cerr := f.Close(); cerr != nil {
                return cerr
        }
        return renameWithRetry(partPath, archivePath)
}

// renameWithRetry — переименование с повторами (~8 с): параллельный скан
// антивируса и файловый индексатор Windows держат файл открытым, и одиночный
// os.Rename падает с «being used by another process».
func renameWithRetry(from, to string) error {
        var err error
        for attempt := 0; attempt < 16; attempt++ {
                if err = os.Rename(from, to); err == nil {
                        return nil
                }
                time.Sleep(500 * time.Millisecond)
        }
        return err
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

// gofileUA — браузерный User-Agent: с голым «Go-http-client» gofile
// (за ним Cloudflare) часто рвёт соединение на своих доменах.
const gofileUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

var (
        gofileWtMu sync.Mutex
        gofileWt   string
)

// gofileWebsiteToken — wt-токен сайта gofile (API contents принимает его
// параметром wt): парсим из global.js на сайте. Сайт недоступен (например,
// у провайдера заблокирован весь gofile) → пустая строка, запрос к contents
// пробуем без wt.
func gofileWebsiteToken() string {
        gofileWtMu.Lock()
        defer gofileWtMu.Unlock()
        if gofileWt != "" {
                return gofileWt
        }
        client := &http.Client{Timeout: 15 * time.Second}
        req, err := http.NewRequest("GET", "https://gofile.io/dist/js/global.js", nil)
        if err != nil {
                return ""
        }
        req.Header.Set("User-Agent", gofileUA)
        resp, err := client.Do(req)
        if err != nil {
                return ""
        }
        defer resp.Body.Close()
        b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
        m := regexp.MustCompile(`websiteToken\s*[:=]\s*"([^"]+)"`).FindSubmatch(b)
        if m == nil {
                return ""
        }
        gofileWt = string(m[1])
        return gofileWt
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
        req, rerr := http.NewRequest("POST", "https://api.gofile.io/accounts", nil)
        if rerr != nil {
                return ""
        }
        req.Header.Set("User-Agent", gofileUA)
        req.Header.Set("Accept", "application/json")
        resp, err := client.Do(req)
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
        api := "https://api.gofile.io/contents/" + url.PathEscape(id) + "?page=1&pageSize=100"
        if wt := gofileWebsiteToken(); wt != "" {
                api += "&wt=" + url.QueryEscape(wt)
        }
        client := &http.Client{Timeout: 20 * time.Second}
        req, _ := http.NewRequest("GET", api, nil)
        req.Header.Set("Authorization", "Bearer "+tok)
        req.Header.Set("User-Agent", gofileUA)
        req.Header.Set("Accept", "application/json")
        resp, err := client.Do(req)
        if err != nil {
                return "", "", false
        }
        defer resp.Body.Close()
        var body struct {
                Status string `json:"status"`
                Data   struct {
                        Type     string `json:"type"`
                        Link     string `json:"link"`
                        Name     string `json:"name"`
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
// пункт получает тёмно-оранжевую подложку и оранжевый текст.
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

// clientBarPaint — полоса «доступна новая версия клиента»: тот же градиентный
// фрейм, что у полосы обновления лаунчера; клик открывает вкладку ЗАГРУЗКИ
// и запускает скачивание (видимость управляется в syncVersions, updates.go).
func clientBarPaint(cwRef **walk.CustomWidget) walk.PaintFunc {
        return func(canvas *walk.Canvas, bounds walk.Rectangle) error {
                clearPaint(canvas, cwRef, brushContent, bounds)
                if frame := frames["play"]; frame != nil {
                        if err := canvas.DrawImageStretchedPixels(frame, bounds); err != nil {
                                return err
                        }
                }
                return canvas.DrawTextPixels("ДОСТУПНА НОВАЯ ВЕРСИЯ КЛИЕНТА — НАЖМИТЕ, ЧТОБЫ СКАЧАТЬ", wfBold, colOnYellow, bounds,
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
