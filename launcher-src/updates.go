package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"rust263launcher/a2s"

	"github.com/lxn/walk"
	dec "github.com/lxn/walk/declarative"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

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
	legacyOutdated := a.remote.LegacyClientOutdated
	a.mu.Unlock()
	lURL, lVer, lKey := a.launcherUpdateAvailable()
	local, legacy := clientVersionInfo(a.resolveGameDir())
	upd := lURL != "" && lVer != ""
	// нужен ли апдейт КЛИЕНТА: (1) версия в servers.json НОВЕЕ установленной,
	// ЛИБО (2) клиент стоит без метки версии (скачан вручную до появления
	// лаунчера), а админ пометил такие установки устаревшими
	// (legacyClientOutdated). Установленная метка НОВЕЕ серверной (метку
	// откатили) — обновлением НЕ считается: звать игрока назад — перекачка
	// тех же файлов (versionNewer). Клиент вовсе не установлен (local == "")
	// — не считаем это «обновлением»: его путь — вкладка ЗАГРУЗКИ, без попапов.
	needClient := remote != "" && local != "" &&
		!versionNewer(local, remote) &&
		(local != remote || (legacy && legacyOutdated))
	// применим ли к этой установке патч «только изменения» (update.from ==
	// локальной версии): чтобы уже в уведомлении честно назвать размер —
	// мегабайты патча вместо ~22 ГБ полной сборки. Сеть — до Synchronize:
	// в UI-поток попадают только готовые строки.
	patch := a.clientPatchAvail(local, remote)
	if !needClient {
		patch = patchAvail{}
	}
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
		if a.lblGfx != nil {
			a.lblGfx.SetText(a.gfxStateText())
		}
		if a.lblUpdate != nil {
			// РАНЬШЕ здесь был только SetVisible, а сам текст метки нигде не
			// задавался (даже в declarative нет Text:) — строка включалась
			// ПУСТОЙ, и игрок не видел уведомления об обновлении клиента.
			// Теперь текст ставится явно при каждом показе.
			if needClient {
				if patch.ok {
					a.lblUpdate.SetText(fmt.Sprintf("Доступна новая версия клиента (%s) — обновление всего %s, полная сборка (%s) не нужна. Вкладка «ЗАГРУЗКИ» → «СКАЧАТЬ КЛИЕНТ».",
						remote, humanMB(float64(patch.size)), humanGB(float64(patch.full))))
				} else {
					a.lblUpdate.SetText("Доступна новая версия клиента (" + remote + ") — нажми «СКАЧАТЬ КЛИЕНТ», лаунчер скачает её по частям и распакует сам.")
				}
			}
			a.lblUpdate.SetVisible(needClient)
		}
		if a.clientBar != nil {
			// полоса обновления клиента внизу окна: горит всё время, пока есть
			// апдейт — в том числе после отказа («Нет») в стартовом диалоге
			a.clientBar.SetVisible(needClient)
		}
		if a.lblLauncherUpd != nil {
			if upd {
				verLabel := lVer
				if lVer == launcherBuild {
					verLabel = "пересобранная сборка " + lVer // метка-дата та же, exe новый
				}
				a.lblLauncherUpd.SetText("Доступна новая версия ЛАУНЧЕРА (" + verLabel + ") — жми «ОБНОВИТЬ ЛАУНЧЕР», лаунчер обновится сам.")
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
		// самообновление: один раз за сессию сразу предлагаем обновиться.
		// Не всплываем, если: (а) игрок уже отказывался от ЭТОГО предложения
		// (ключ версия|размер в launcher_declined.txt — следующая сборка
		// спросит снова), (б) обновлялись меньше 10 минут назад — raw-CDN до
		// 5 минут отдаёт старый размер exe, и лаунчер видел бы ложную
		// «пересборку» и предлагал обновление по кругу.
		if upd && atomic.CompareAndSwapInt32(&a.updateAsked, 0, 1) {
			verLabel := lVer
			if lVer == launcherBuild {
				verLabel = "пересобранная сборка " + lVer
			}
			switch {
			case lKey != "" && readLauncherDeclined() == lKey:
				// уже отклонял это предложение — тихо; полоса и кнопка видны
			case time.Since(lastLauncherUpdated()) < 10*time.Minute:
				// только что обновлялись — ждём, пока CDN отдаст свежий размер
			default:
				if walk.MsgBox(a.mw, "Обновление лаунчера",
					"Доступна новая версия лаунчера ("+verLabel+").\nОбновить сейчас? Лаунчер сам скачает её и перезапустится.",
					walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) == walk.DlgCmdYes {
					go a.updateLauncher()
				} else {
					writeLauncherDeclined(lKey)
				}
			}
		}
		// обновление КЛИЕНТА: стартовый вопрос — один раз за сессию
		// (clientAsked) и только когда ничего не качается; «Нет»
		// запоминается в client_declined.txt и не спрашивается снова до
		// следующей версии. Полоса и красная строка видны в любом случае.
		if needClient && atomic.LoadInt32(&a.busy) == 0 && atomic.CompareAndSwapInt32(&a.clientAsked, 0, 1) {
			if readClientDeclined() == remote {
				// уже отказывался от этой версии — тихо
			} else {
				// с патчем игрок сразу видит, что качать 22 ГБ не придётся:
				// только изменившиеся файлы (сотни МБ)
				text := fmt.Sprintf("Доступна новая версия клиента (%s).\nСкачать сейчас? Лаунчер сам скачает её по частям и распакует.", remote)
				if patch.ok {
					text = fmt.Sprintf("Доступна новая версия клиента (%s).\nСкачается только ОБНОВЛЕНИЕ: %s — полная сборка (%s) не нужна.\nОбновить сейчас?",
						remote, humanMB(float64(patch.size)), humanGB(float64(patch.full)))
				}
				if walk.MsgBox(a.mw, "Обновление клиента", text,
					walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) == walk.DlgCmdYes {
					a.applyTabUI("dl")
					go a.startDownload()
				} else {
					writeClientDeclined(remote)
				}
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
	// тот же критерий, что в syncVersions: версия отличается ЛИБО «ручная»
	// установка (без метки) помечена в servers.json устаревшей
	local, legacy := clientVersionInfo(a.resolveGameDir())
	if cfg.ClientVersion != "" && local != "" && !versionNewer(local, cfg.ClientVersion) &&
		(local != cfg.ClientVersion || (legacy && cfg.LegacyClientOutdated)) {
		if patch := a.clientPatchAvail(local, cfg.ClientVersion); patch.ok {
			// патч применим: сразу говорим, что полные ~22 ГБ качать не придётся
			b.WriteString(fmt.Sprintf("ВАЖНО: доступна новая версия клиента (%s). Обновление весит только %s — полная сборка не нужна. Вкладка «ЗАГРУЗКИ» → «СКАЧАТЬ КЛИЕНТ».\n\n",
				cfg.ClientVersion, humanMB(float64(patch.size))))
		} else {
			b.WriteString("ВАЖНО: доступна новая версия клиента (" + cfg.ClientVersion +
				"). Вкладка «ЗАГРУЗКИ» → «СКАЧАТЬ КЛИЕНТ».\n\n")
		}
	}
	if lURL, lVer, _ := a.launcherUpdateAvailable(); lURL != "" {
		verLabel := lVer
		if lVer == launcherBuild {
			verLabel = "пересобранная сборка " + lVer
		}
		b.WriteString("ВАЖНО: вышла новая версия ЛАУНЧЕРА (" + verLabel +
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

// launcherUpdateAvailable — есть ли обновление самого лаунчера. Два случая:
//  1. метка версии в servers.json отличается от вшитой в exe — обычное
//     обновление (с защитой от повтора: отмеченная launcher_version.txt не
//     предлагается снова);
//  2. метка совпала с нашей, но exe на сервере ПЕРЕСОБРАН. Метка версии —
//     дата, поэтому хоть 100 обновлений за день носят одну метку: пересборку
//     ловим по размеру файла на сервере (HEAD) — отличается от размера нашего
//     exe = на сервере другая сборка. Именно так игрок получает обновление
//     сразу, и метка-дата больше никогда не «молча проглатывает» релиз
//     (причина бага «обнова не приходит»).
func (a *App) launcherUpdateAvailable() (url, want, key string) {
	a.mu.Lock()
	url, want = a.remote.LauncherURL, a.remote.LauncherVersion
	a.mu.Unlock()
	if url == "" || want == "" {
		return "", "", ""
	}
	if want != launcherBuild {
		if seen := readLauncherSeen(); seen == want {
			return "", "", "" // эту версию уже успешно ставили
		}
		return url, want, want
	}
	// пересборка с той же меткой-датой: ловим по размеру exe на сервере.
	// Размер СОВПАЛ с нашим файлом — на сервере та же сборка, обновления нет:
	// без этой проверки каждый запуск снова предлагал бы «пересобранную
	// сборку» тем, кто уже обновился, и вечно держал полосу обновления.
	// key = «версия|размер»: по нему игрок может один раз ответить «Нет»
	// (launcher_declined.txt), и окно не всплывает до СЛЕДУЮЩЕЙ сборки.
	if n, local, ok := remoteExeSize(url); ok {
		if n == local {
			return "", "", ""
		}
		return url, want, fmt.Sprintf("%s|%d", want, n)
	}
	return "", "", ""
}

// remoteExeSize — размер exe на сервере и размер нашего exe (HEAD: прямая
// ссылка + зеркало jsDelivr). ok=false при ошибке сети/неизвестном размере:
// молчим, не пугаем игрока ложным «есть обновление».
func remoteExeSize(url string) (remote, local int64, ok bool) {
	exe, err := os.Executable()
	if err != nil {
		return 0, 0, false
	}
	fi, err := os.Stat(exe)
	if err != nil || fi.Size() <= 0 {
		return 0, 0, false
	}
	local = fi.Size()
	candidates := []string{url}
	if m := a2s.MirrorURL(url); m != "" {
		candidates = append(candidates, m)
	}
	client := &http.Client{Timeout: 15 * time.Second}
	for _, u := range candidates {
		// raw кэшируется в CDN до ~5 минут — бастер выводит из кэша свежий файл
		if strings.Contains(u, "raw.githubusercontent.com") && !strings.Contains(u, "?") {
			u += fmt.Sprintf("?nocache=%d", time.Now().Unix())
		}
		req, rerr := http.NewRequest("HEAD", u, nil)
		if rerr != nil {
			continue
		}
		resp, derr := client.Do(req)
		if derr != nil {
			continue
		}
		n := resp.ContentLength
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && n > 0 {
			return n, local, true
		}
	}
	return 0, local, false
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
// (нет прав) — новый exe кладётся рядом как Rust263Launcher_new.exe и сразу
// запускается: при старте он сам подменит старый файл (cleanupAfterUpdate).
// Хвосты (_old.exe, .update) подчищаются при каждом запуске — у игрока
// всегда остаётся ровно один лаунчер.
func (a *App) updateLauncher() {
	if !atomic.CompareAndSwapInt32(&a.busy, 0, 1) {
		a.syncStatus("Дождитесь завершения текущей загрузки.")
		return
	}
	defer atomic.StoreInt32(&a.busy, 0)

	url, want, _ := a.launcherUpdateAvailable()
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
	label := want
	if want == launcherBuild {
		label = "пересобранная сборка " + want // метка-дата та же, но exe новый
	}
	old := filepath.Join(dir, "Rust263Launcher_old.exe")
	_ = os.Remove(old)
	if rerr := renameWithRetry(exe, old); rerr != nil {
		// текущий файл не переименовался (права/антивирус) — кладём новый
		// рядом под именем _new.exe и запускаем: при старте он сам подменит
		// старый файл (cleanupAfterUpdate), двух лаунчеров не останется.
		final := filepath.Join(dir, "Rust263Launcher_new.exe")
		_ = os.Remove(final)
		if err2 := renameWithRetry(tmp, final); err2 == nil {
			writeLauncherSeen(want)
			writeLauncherUpdatedAt()
			cmd := exec.Command(final)
			cmd.Dir = dir
			if serr := cmd.Start(); serr == nil {
				os.Exit(0) // новый экземпляр уже стартовал — этот закрывается
			}
			walk.MsgBox(a.mw, "Обновление скачано",
				"Новая версия ("+label+") скачана:\n"+final+"\n\nЗапусти её — она сама подменит старый лаунчер.",
				walk.MsgBoxIconInformation)
			return
		}
		walk.MsgBox(a.mw, "Обновление лаунчера", "Не удалось записать новый exe: "+rerr.Error(), walk.MsgBoxIconError)
		return
	}
	if rerr := renameWithRetry(tmp, exe); rerr != nil {
		_ = os.Rename(old, exe) // откат: возвращаем рабочий файл на место
		walk.MsgBox(a.mw, "Обновление лаунчера", "Не удалось подменить exe: "+rerr.Error(), walk.MsgBoxIconError)
		return
	}
	a.syncStatus("Обновление готово, перезапускаюсь…")
	writeLauncherSeen(want)
	writeLauncherUpdatedAt()
	cmd := exec.Command(exe)
	cmd.Dir = dir
	if serr := cmd.Start(); serr != nil {
		walk.MsgBox(a.mw, "Обновление готово",
			"Новая версия ("+label+") скачана:\n"+exe+"\n\nЗапусти её вручную.", walk.MsgBoxIconInformation)
		return
	}
	os.Exit(0) // новый экземпляр уже стартовал — этот закрывается
}

// ---------------------------------------------------------------- выбор папки

var (
	dllShell32               = windows.NewLazySystemDLL("shell32.dll")
	procSHBrowseForFolderW   = dllShell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDListW = dllShell32.NewProc("SHGetPathFromIDListW")
)

// browseInfoW — BROWSEINFOW из shell32 (в lxn/win его нет): параметры
// системного диалога выбора папки. Поля обязаны совпадать с настоящей
// структурой WinAPI ТОЧНО: в ней НЕТ pidlRoot, и любое лишнее поле
// сдвигает смещения — Windows читает pszDisplayName как NULL и при
// нажатии «ОК» пишет имя папки по нулевому адресу (вылет лаунчера).
type browseInfoW struct {
	hwndOwner      uintptr
	pszDisplayName *uint16 // буфер под отображаемое имя папки (MAX_PATH)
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
	disp := make([]uint16, 260) // по документации буфер = MAX_PATH символов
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
	// SHGetPathFromIDListW(pidl, buf) пишет путь в НАШ буфер и возвращает
	// BOOL. Раньше буфер не передавали, а BOOL трактовали как указатель
	// на путь — чтение по адресу 0x1 роняло лаунчер сразу после выбора.
	buf := make([]uint16, 1024)
	ok, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&buf[0])))
	if ok == 0 {
		return "", false
	}
	return windows.UTF16PtrToString(&buf[0]), true
}

// ---------------------------------------------------------------- настройки

// comboRef — связь одной персональной настройки с её ComboBox в диалоге.
type comboRef struct {
	s  gfxSetting
	cb *walk.ComboBox
}

// openSettings — диалог настроек из пяти вкладок: запуск, пресет/FPS/память,
// персональные настройки графики, тени и эффекты, экран. Персональные
// настройки (см. gfx.go) поверх пресета: «Не менять» = берётся значение
// пресета, конкретное значение = жёстко прописывается в cfg/client.cfg.
func (a *App) openSettings() {
	var dlg *walk.Dialog
	var leDir *walk.LineEdit
	var cbGfx, cbFps, cbMem *walk.ComboBox
	var cbPrio, cbGPU, cbFSO *walk.CheckBox

	// персональных настроек конечное число — ссылки на их ComboBox стабильны
	n := 0
	for i := range gfxSettings {
		if len(gfxSettings[i].opts) > 0 {
			n++
		}
	}
	allRefs := make([]comboRef, 0, n)

	// gridPage — Grid «подпись — комбобокс» (две пары в строке) для страницы
	// с номером page: 1 = Графика, 2 = Тени и эффекты, 3 = Экран.
	gridPage := func(page int) dec.Widget {
		var kids []dec.Widget
		for i := range gfxSettings {
			s := gfxSettings[i]
			if s.page != page || len(s.opts) == 0 {
				continue
			}
			allRefs = append(allRefs, comboRef{s: s})
			ref := &allRefs[len(allRefs)-1]
			idx := 0
			if v := strings.TrimSpace(a.settings.GfxOverrides[s.id]); v != "" {
				idx = overrideIndex(s, v)
			}
			kids = append(kids,
				dec.Label{Text: s.label, TextColor: colText},
				dec.ComboBox{AssignTo: &ref.cb, Model: overrideNames(s), CurrentIndex: idx},
			)
		}
		return dec.Composite{Layout: dec.Grid{Columns: 4, Spacing: 4}, Children: kids}
	}

	exePath := func() string {
		dir := a.settings.GameDir
		if p := strings.TrimSpace(leDir.Text()); p != "" {
			dir = p
		}
		return filepath.Join(dir, "RustClient.exe")
	}

	_, runErr := (dec.Dialog{
		AssignTo:   &dlg,
		Title:      "Настройки",
		Background: dB(colSide),
		MinSize:    dec.Size{Width: 780, Height: 620},
		Layout:     dec.VBox{Margins: dec.Margins{Left: 12, Right: 12, Top: 10, Bottom: 10}, Spacing: 4},
		Children: []dec.Widget{
			dec.TabWidget{
				Pages: []dec.TabPage{
					{
						Title:  "Запуск",
						Layout: dec.VBox{Spacing: 6},
						Children: []dec.Widget{
							dec.Label{Text: "Папка игры (куда распаковать клиент):", TextColor: colText},
							dec.Composite{
								Layout: dec.HBox{MarginsZero: true, Spacing: 6},
								Children: []dec.Widget{
									dec.LineEdit{AssignTo: &leDir, Text: a.settings.GameDir, CueBanner: `C:\Rust263`},
									dec.PushButton{Text: "Обзор…", MinSize: dec.Size{Width: 90}, OnClicked: func() {
										if p, ok := browseFolder(dlg.Handle(), "Выбери папку для установки клиента"); ok && p != "" {
											leDir.SetText(p)
										}
									}},
								},
							},
							dec.VSpacer{Size: 8},
							dec.CheckBox{AssignTo: &cbPrio, Text: "Запускать игру с высоким приоритетом", Checked: a.settings.PriorityHigh},
							dec.Label{Text: "Помогает, когда фоном открыты браузер или Discord — ОС реже отнимает время у игры.", TextColor: colTextDim, Font: fontSubtitle},
							dec.VSpacer{Size: 8},
							dec.CheckBox{AssignTo: &cbGPU, Text: "Запускать игру на производительном GPU (ноутбуки с двумя видеокартами)",
								Checked: gpuPrefActive(filepath.Join(a.settings.GameDir, "RustClient.exe"))},
							dec.CheckBox{AssignTo: &cbFSO, Text: "Отключить «оптимизации полного экрана» Windows (стабильнее FPS)",
								Checked: fsoActive(filepath.Join(a.settings.GameDir, "RustClient.exe"))},
							dec.VSpacer{StretchFactor: 1},
							dec.Label{Text: "Фиксы пишутся только в реестр текущего пользователя (без прав администратора);", TextColor: colTextDim, Font: fontSubtitle},
							dec.Label{Text: "снял галочку — сохранил — всё вернулось как было. Применяются при сохранении.", TextColor: colTextDim, Font: fontSubtitle},
						},
					},
					{
						Title:  "Пресет и FPS",
						Layout: dec.VBox{Spacing: 6},
						Children: []dec.Widget{
							dec.Label{Text: "Пресет графики (как в новом Rust):", TextColor: colText},
							dec.ComboBox{AssignTo: &cbGfx, Model: presetNames, CurrentIndex: presetIndex(a.settings.GraphicsPreset)},
							dec.Label{Text: "Лимит FPS:", TextColor: colText},
							dec.ComboBox{AssignTo: &cbFps, Model: fpsNames, CurrentIndex: fpsIndex(a.settings.FpsLimit)},
							dec.Label{Text: "Память и фризы (сборщик мусора):", TextColor: colText},
							dec.ComboBox{AssignTo: &cbMem, Model: memNames, CurrentIndex: memIndex(a.settings.MemMode)},
							dec.VSpacer{Size: 4},
							dec.Label{Text: "gc.buffer — буфер сборщика мусора (в игре по умолчанию 256 МБ). Больше буфер = реже циклы сборки =", TextColor: colTextDim, Font: fontSubtitle},
							dec.Label{Text: "меньше фризов, но выше расход ОЗУ; 1024–2048 МБ ставь при 16+ ГБ ОЗУ. «Экономия ОЗУ» собирает мусор чаще:", TextColor: colTextDim, Font: fontSubtitle},
							dec.Label{Text: "пиковое потребление памяти ниже, нагрузка на процессор чуть выше.", TextColor: colTextDim, Font: fontSubtitle},
							dec.VSpacer{Size: 4},
							dec.Label{Text: "Пресет дописывается в cfg/client.cfg перед каждым запуском игры:", TextColor: colTextDim, Font: fontSubtitle},
							dec.Label{Text: "чувствительность, звук и бинды не трогаются. «Не менять» = как выставлено в игре.", TextColor: colTextDim, Font: fontSubtitle},
						},
					},
					{
						Title:  "Графика",
						Layout: dec.VBox{MarginsZero: true, Spacing: 6},
						Children: []dec.Widget{
							gridPage(1),
							dec.VSpacer{StretchFactor: 1},
							dec.Label{Text: "«Не менять» = значение из пресета. Конкретное значение перекрывает пресет.", TextColor: colTextDim, Font: fontSubtitle},
						},
					},
					{
						Title:  "Тени и эффекты",
						Layout: dec.VBox{MarginsZero: true, Spacing: 6},
						Children: []dec.Widget{
							gridPage(2),
							dec.VSpacer{StretchFactor: 1},
							dec.Label{Text: "Тени — самая дорогая часть картинки: «Нет» + дистанция 50 дают максимальный FPS.", TextColor: colTextDim, Font: fontSubtitle},
						},
					},
					{
						Title:  "Экран",
						Layout: dec.VBox{MarginsZero: true, Spacing: 6},
						Children: []dec.Widget{
							gridPage(3),
							dec.VSpacer{StretchFactor: 1},
							dec.Label{Text: "Режим экрана и разрешение применяются параметрами запуска движка Unity —", TextColor: colTextDim, Font: fontSubtitle},
							dec.Label{Text: "работают на любой сборке клиента и применяются при следующем запуске игры.", TextColor: colTextDim, Font: fontSubtitle},
						},
					},
				},
			},
			dec.Composite{
				Layout: dec.HBox{},
				Children: []dec.Widget{
					dec.PushButton{Text: "Сохранить", OnClicked: func() {
						if p := strings.TrimSpace(leDir.Text()); p != "" {
							a.settings.GameDir = p
						}
						if cbGfx != nil {
							if i := cbGfx.CurrentIndex(); i >= 0 && i < len(presetKeys) {
								a.settings.GraphicsPreset = presetKeys[i]
							}
						}
						if cbFps != nil {
							if i := cbFps.CurrentIndex(); i >= 0 && i < len(fpsKeys) {
								a.settings.FpsLimit = fpsKeys[i]
							}
						}
						if cbMem != nil {
							if i := cbMem.CurrentIndex(); i >= 0 && i < len(memKeys) {
								a.settings.MemMode = memKeys[i]
							}
						}
						a.settings.PriorityHigh = cbPrio != nil && cbPrio.Checked()
						ov := a.settings.GfxOverrides
						if ov == nil {
							ov = map[string]string{}
						}
						for _, r := range allRefs {
							if r.cb == nil {
								continue
							}
							ov[r.s.id] = overrideValue(r.s, r.cb.CurrentIndex())
						}
						a.settings.GfxOverrides = ov
						if err := saveSettings(a.settings); err != nil {
							walk.MsgBox(dlg, "Ошибка", "Не удалось сохранить настройки: "+err.Error(), walk.MsgBoxIconError)
							return
						}
						// системные фиксы — по пути exe в актуальной папке игры
						exe := exePath()
						if cbGPU != nil {
							if err := setGPUPreference(exe, cbGPU.Checked()); err != nil {
								walk.MsgBox(dlg, "Фикс GPU", "Не удалось записать в реестр:\n"+err.Error(), walk.MsgBoxIconWarning)
							}
						}
						if cbFSO != nil {
							if err := setFSO(exe, cbFSO.Checked()); err != nil {
								walk.MsgBox(dlg, "Фикс экрана", "Не удалось записать в реестр:\n"+err.Error(), walk.MsgBoxIconWarning)
							}
						}
						if err := a.writeClientCfg(); err != nil {
							walk.MsgBox(dlg, "Настройки",
								"Настройки сохранены, но записать cfg/client.cfg пока не удалось:\n"+err.Error()+
									"\n\nПресет применится перед запуском игры.",
								walk.MsgBoxIconWarning)
						}
						// показать игроку, что оптимизация включилась и куда записалась:
						// раньше диалог закрывался молча — казалось, что «настройки не пришли»
						a.syncStatus("Настройки сохранены. " + a.gfxStateText())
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
