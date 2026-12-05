package main

import (
        "crypto/sha256"
        "encoding/hex"
        "encoding/json"
        "errors"
        "fmt"
        "io"
        "net/http"
        "os"
        "path/filepath"
        "strings"
        "sync"
        "sync/atomic"
        "time"

        "rust263launcher/a2s"

        "github.com/lxn/walk"
)

// ---------------------------------------------------------------- манифест клиента

// clientManifest — описание сборки клиента в client-manifest.json (репозиторий):
// версия, архив и список частей. Лаунчер качает части по очереди (с докачкой),
// проверяет SHA-256 каждой части и всего архива, склеивает и распаковывает.
// GitHub Releases принимает файлы не больше 2 ГБ — поэтому архив режется на
// части скриптом tools/pack_client.py, а workflow «Манифест клиента» при
// публикации релиза client-* сам обновляет этот файл: игроки получают
// обновление сразу после загрузки, без расписания.
type clientManifest struct {
        Version string          `json:"version"`
        Archive string          `json:"archive"`
        Size    int64           `json:"size"`
        SHA256  string          `json:"sha256"`
        Parts   []manifestPart  `json:"parts"`
        Update  *manifestUpdate `json:"update,omitempty"`
        Updated string          `json:"updated"`
}

// manifestUpdate — секция «update»: патч-пакет, обновляющий УСТАНОВЛЕННЫЙ
// клиент версии From до версии манифеста без перекачивания всей сборки
// (~22 ГБ). Пакет — zip (при разрезании на части — .zip.001…), внутри только
// новые/изменившиеся файлы с той же структурой папок, что у клиента; Remove —
// относительные пути файлов, удалённых в новой версии (лаунчер сносит их
// после распаковки). Пакет готовит tools/make_update.py: сравнивает старую и
// новую папки клиента по SHA-256 каждого файла и складывает отличия в zip.
// Игрокам с другой установленной версией (или без клиента) пакет не
// предлагается — они качают полную сборку по parts, как раньше.
type manifestUpdate struct {
        From   string         `json:"from"`
        Size   int64          `json:"size"`
        SHA256 string         `json:"sha256"`
        Parts  []manifestPart `json:"parts"`
        Remove []string       `json:"remove,omitempty"`
}

// totalSize — суммарный размер частей патч-пакета (для диалога и прогресса).
func (u *manifestUpdate) totalSize() int64 {
        if u.Size > 0 {
                return u.Size
        }
        var s int64
        for _, p := range u.Parts {
                s += p.Size
        }
        return s
}

// usableUpdate — патч применим: секция заполнена и не «обновление в себя же»
// (поломанный манифест не должен зациклить обновление).
func (m *clientManifest) usableUpdate() *manifestUpdate {
        if m.Update == nil || m.Update.From == "" || len(m.Update.Parts) == 0 || m.Update.From == m.Version {
                return nil
        }
        return m.Update
}

type manifestPart struct {
        File   string `json:"file"`
        URL    string `json:"url"`
        Size   int64  `json:"size"`
        SHA256 string `json:"sha256"`
}

func (m *clientManifest) totalSize() int64 {
        if m.Size > 0 {
                return m.Size
        }
        var s int64
        for _, p := range m.Parts {
                s += p.Size
        }
        return s
}

// fetchClientManifest — скачать и разобрать client-manifest.json (raw-ссылка
// с антикэш-параметром, затем зеркало jsDelivr). ok=false — файл недоступен
// или без частей: лаунчер идёт по старой схеме (downloadUrl).
func fetchClientManifest(rawURL string) (clientManifest, bool) {
        var m clientManifest
        for _, u := range manifestURLs(rawURL) {
                client := &http.Client{Timeout: 10 * time.Second}
                resp, err := client.Get(u)
                if err != nil {
                        continue
                }
                data, rerr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
                resp.Body.Close()
                if rerr != nil || resp.StatusCode != http.StatusOK {
                        continue
                }
                if jerr := json.Unmarshal(data, &m); jerr != nil {
                        continue
                }
                return m, len(m.Parts) > 0
        }
        return m, false
}

// manifestURLs — raw-ссылка с антикэш-параметром + зеркало jsDelivr
// (raw кэшируется в CDN до ~5 минут — сразу после публикации релиза манифест
// должен доходить свежим).
func manifestURLs(rawURL string) []string {
        out := []string{}
        if strings.Contains(rawURL, "raw.githubusercontent.com") && !strings.Contains(rawURL, "?") {
                out = append(out, fmt.Sprintf("%s?nocache=%d", rawURL, time.Now().Unix()))
        } else {
                out = append(out, rawURL)
        }
        if m := a2s.MirrorURL(rawURL); m != "" {
                out = append(out, m)
        }
        return out
}

// effectiveManifestURL — ссылка на манифест из servers.json (пусто = не задана).
func (a *App) effectiveManifestURL() string {
        a.mu.Lock()
        defer a.mu.Unlock()
        return strings.TrimSpace(a.remote.ClientManifest)
}

// patchAvail — результат проверки «есть ли патч для этой установки»:
// ok=true — манифест содержит секцию update, применимую к локальной версии
// (update.from совпал); size — что скачается по патчу, full — что пришлось
// бы качать без него (полная сборка).
type patchAvail struct {
        ok   bool
        size int64
        full int64
}

// patchCache — кэш последней проверки: список серверов обновляется раз в
// минуту, но манифест незачем дёргать сетью каждый раз — для одной и той же
// пары версий достаточно раза в 5 минут (raw.githubusercontent.com всё равно
// кэшируется в CDN до ~5 минут).
var patchCacheMu sync.Mutex

var patchCache struct {
        key   string // «локальная версия|актуальная версия»
        at    time.Time
        avail patchAvail
}

// clientPatchAvail — применим ли патч-пакет из client-manifest.json к
// установленному клиенту версии local (используется, чтобы уже в
// уведомлении об обновлении честно назвать размер: мегабайты патча вместо
// ~22 ГБ полной сборки). ok=false — патча нет, версия не та или манифест
// недоступен: обновление идёт полной сборкой, как раньше.
func (a *App) clientPatchAvail(local, remote string) patchAvail {
        if local == "" || remote == "" || local == remote {
                return patchAvail{}
        }
        key := local + "|" + remote
        patchCacheMu.Lock()
        if patchCache.key == key && time.Since(patchCache.at) < 5*time.Minute {
                r := patchCache.avail
                patchCacheMu.Unlock()
                return r
        }
        patchCacheMu.Unlock()

        var res patchAvail
        if murl := a.effectiveManifestURL(); murl != "" {
                if m, fetched := fetchClientManifest(murl); fetched {
                        if upd := m.usableUpdate(); upd != nil && upd.From == local {
                                res = patchAvail{ok: true, size: upd.totalSize(), full: m.totalSize()}
                        }
                }
        }
        patchCacheMu.Lock()
        patchCache.key, patchCache.at, patchCache.avail = key, time.Now(), res
        patchCacheMu.Unlock()
        return res
}

// fileSHA256 — хеш файла (пустая строка при ошибке чтения).
func fileSHA256(path string) string {
        f, err := os.Open(path)
        if err != nil {
                return ""
        }
        defer f.Close()
        h := sha256.New()
        if _, err := io.Copy(h, f); err != nil {
                return ""
        }
        return hex.EncodeToString(h.Sum(nil))
}

// fileSHA256Matches — совпадает ли хеш файла с ожидаемым (пустой want =
// проверка отключена). Возвращает факт совпадения и фактический хеш.
func fileSHA256Matches(path, want string) (bool, string) {
        got := fileSHA256(path)
        if got == "" {
                return false, got
        }
        if strings.TrimSpace(want) == "" {
                return true, got
        }
        return strings.EqualFold(got, strings.TrimSpace(want)), got
}

// downloadManifestWorker — скачать клиент частями по манифесту, проверить
// контрольные суммы, склеить архив и распаковать. Каждая часть качается с
// докачкой (файл .part), уже целые части при повторном запуске пропускаются.
func (a *App) downloadManifestWorker(m clientManifest, dir, version string) {
        defer a.setButtons(true)
        a.syncStatus("Подготовка…")
        _ = os.MkdirAll(dir, 0o755)
        parent := filepath.Dir(dir)
        partsDir := filepath.Join(parent, "Rust263_parts")
        _ = os.MkdirAll(partsDir, 0o755)
        archivePath := filepath.Join(parent, "Rust263_client.download")

        // Метка версии берётся из МАНИФЕСТА, а не из servers.json: манифест
        // обновляется workflow сразу после публикации релиза client-* и всегда
        // соответствует тому, что сейчас реально скачается. servers.json может
        // отставать (кэш CDN, ручное обновление администратором): если записать
        // в client_version.txt отстающую метку, после установки лаунчер будет
        // считать свежую сборку «старой». Плюс золотое правило релизов: новая
        // сборка клиента обязана получать НОВУЮ метку версии (263 → 263.1 …)
        // и в манифесте, и в servers.json — одинаковые метки уведомление об
        // обновлении не порождают никогда («обнова клиента не пришла»).
        if m.Version != "" {
                version = m.Version
        }
        total := m.totalSize()
        atomic.StoreInt64(&a.dlTotal, total)
        var doneTotal int64
        for i, p := range m.Parts {
                if a.cancelDL.Load() {
                        a.syncStatus("Загрузка отменена. Прогресс сохранён — продолжится при следующем скачивании.")
                        return
                }
                label := fmt.Sprintf("Часть %d/%d", i+1, len(m.Parts))
                dst := filepath.Join(partsDir, filepath.Base(p.File))
                atomic.StoreInt64(&a.dlBase, doneTotal)
                // уже скачанная часть (повторный запуск после отмены) — пропускаем
                if ok, _ := fileSHA256Matches(dst, p.SHA256); ok {
                        doneTotal += p.Size
                        continue
                }
                a.dlLabel = label
                a.syncStatus(label + ": скачивание…")
                if err := downloadFile(p.URL, dst, dst+".part", a, ""); err != nil {
                        if errors.Is(err, errCancelled) {
                                a.syncStatus("Загрузка отменена. Прогресс сохранён — продолжится при следующем скачивании.")
                                return
                        }
                        a.syncStatus("Ошибка: " + err.Error())
                        walk.MsgBox(a.mw, "Ошибка", label+": "+err.Error(), walk.MsgBoxIconError)
                        return
                }
                if p.SHA256 != "" {
                        a.syncStatus(label + ": проверка контрольной суммы…")
                        if ok, got := fileSHA256Matches(dst, p.SHA256); !ok {
                                _ = os.Remove(dst)
                                a.syncStatus("Ошибка: контрольная сумма части не совпала")
                                walk.MsgBox(a.mw, "Ошибка",
                                        label+": контрольная сумма не совпала.\nОжидалась: "+strings.ToLower(p.SHA256)+
                                                "\nПолучена: "+got+"\n\nЧасть удалена — запусти скачивание снова.",
                                        walk.MsgBoxIconError)
                                return
                        }
                }
                doneTotal += p.Size
        }

        // склеиваем части в один архив, одновременно считая его SHA-256
        a.syncStatus("Склеивание архива (это может занять пару минут)…")
        a.syncProgress(0)
        got, jerr := joinParts(partsDir, m, archivePath)
        if jerr != nil {
                a.syncStatus("Ошибка: " + jerr.Error())
                walk.MsgBox(a.mw, "Ошибка", "Не удалось собрать архив: "+jerr.Error(), walk.MsgBoxIconError)
                return
        }
        if m.SHA256 != "" && !strings.EqualFold(got, strings.TrimSpace(m.SHA256)) {
                _ = os.Remove(archivePath)
                a.syncStatus("Ошибка: контрольная сумма архива не совпала")
                walk.MsgBox(a.mw, "Ошибка",
                        "Контрольная сумма архива не совпала.\nОжидалась: "+strings.ToLower(m.SHA256)+
                                "\nПолучена: "+got+"\n\nАрхив удалён — запусти скачивание снова.",
                        walk.MsgBoxIconError)
                return
        }

        if err := a.extractAndFinalize(archivePath, dir, version); err != nil {
                a.syncStatus("Ошибка распаковки: " + err.Error())
                walk.MsgBox(a.mw, "Ошибка", err.Error(), walk.MsgBoxIconError)
                return
        }
        _ = os.RemoveAll(partsDir)
}

// joinParts — склеить части из partsDir в один архив в порядке манифеста.
// Возвращает SHA-256 результата (хеш считается на лету, без повторного
// чтения десятков гигабайт). Временный файл переименовывается с повторами —
// антивирус держит свежесозданный файл открытым несколько секунд.
func joinParts(partsDir string, m clientManifest, dst string) (string, error) {
        _ = os.Remove(dst)
        tmp := dst + ".tmp"
        _ = os.Remove(tmp)
        out, err := os.Create(tmp)
        if err != nil {
                return "", err
        }
        h := sha256.New()
        buf := make([]byte, 8*1024*1024)
        fail := func(e error) (string, error) {
                out.Close()
                _ = os.Remove(tmp)
                return "", e
        }
        for _, p := range m.Parts {
                src, err := os.Open(filepath.Join(partsDir, filepath.Base(p.File)))
                if err != nil {
                        return fail(err)
                }
                for {
                        n, rerr := src.Read(buf)
                        if n > 0 {
                                if _, werr := out.Write(buf[:n]); werr != nil {
                                        src.Close()
                                        return fail(werr)
                                }
                                _, _ = h.Write(buf[:n])
                        }
                        if rerr == io.EOF {
                                break
                        }
                        if rerr != nil {
                                src.Close()
                                return fail(rerr)
                        }
                }
                src.Close()
        }
        if err := out.Close(); err != nil {
                _ = os.Remove(tmp)
                return "", err
        }
        return hex.EncodeToString(h.Sum(nil)), renameWithRetry(tmp, dst)
}
