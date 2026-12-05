package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lxn/walk"
)

// ---------------------------------------------------------------- патч-пакет

// applyUpdateWorker — быстрое обновление по патч-пакету из секции «update»
// client-manifest.json: качаем только изменившиеся файлы (сотни мегабайт
// вместо ~22 ГБ), проверяем SHA-256 каждой части и всего zip, распаковываем
// ПОВЕРХ установленного клиента, удаляем файлы из списка remove и пишем новую
// метку версии. Метка пишется только после успешной распаковки — сорванный
// апдейт оставляет старую версию, и игрок может просто повторить попытку
// (докачка частей сохраняется) или скачать полную сборку.
func (a *App) applyUpdateWorker(m clientManifest, dir string) {
	defer a.setButtons(true)
	upd := m.usableUpdate()
	if upd == nil || dir == "" {
		return
	}

	// игра держит свои exe/dll открытыми: распаковка поверх работающего
	// клиента упадёт на середине, поэтому проверяем ДО скачивания
	if gameLooksRunning(dir) {
		askCloseGame(a, dir)
		if gameLooksRunning(dir) {
			a.syncStatus("Обновление отменено: игра запущена. Закрой Rust и попробуй снова.")
			return
		}
	}

	a.syncStatus("Подготовка обновления…")
	_ = os.MkdirAll(dir, 0o755)
	parent := filepath.Dir(dir)
	partsDir := filepath.Join(parent, "Rust263_parts")
	_ = os.MkdirAll(partsDir, 0o755)
	packPath := filepath.Join(parent, "Rust263_update.download")

	total := upd.totalSize()
	atomic.StoreInt64(&a.dlTotal, total)
	atomic.StoreInt64(&a.dlBase, 0)
	var doneTotal int64
	for i, p := range upd.Parts {
		if a.cancelDL.Load() {
			a.syncStatus("Загрузка отменена. Прогресс сохранён — продолжится при следующем обновлении.")
			return
		}
		label := fmt.Sprintf("Обновление: часть %d/%d", i+1, len(upd.Parts))
		dst := filepath.Join(partsDir, filepath.Base(p.File))
		atomic.StoreInt64(&a.dlBase, doneTotal)
		// часть с прошлого раза (проверена по SHA-256) — пропускаем
		if ok, _ := fileSHA256Matches(dst, p.SHA256); ok {
			doneTotal += p.Size
			continue
		}
		a.dlLabel = label
		a.syncStatus(label + ": скачивание…")
		if err := downloadFile(p.URL, dst, dst+".part", a, ""); err != nil {
			if errors.Is(err, errCancelled) {
				a.syncStatus("Загрузка отменена. Прогресс сохранён — продолжится при следующем обновлении.")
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
						"\nПолучена: "+got+"\n\nЧасть удалена — запусти обновление снова.",
					walk.MsgBoxIconError)
				return
			}
		}
		doneTotal += p.Size
	}

	// склеиваем части (одна часть — просто переиспользуем склейку) и сверяем
	// SHA-256 всего пакета
	a.syncStatus("Подготовка пакета обновления…")
	a.syncProgress(0)
	pack := clientManifest{Parts: upd.Parts, SHA256: upd.SHA256, Size: upd.Size}
	got, jerr := joinParts(partsDir, pack, packPath)
	if jerr != nil {
		a.syncStatus("Ошибка: " + jerr.Error())
		walk.MsgBox(a.mw, "Ошибка", "Не удалось собрать пакет обновления: "+jerr.Error(), walk.MsgBoxIconError)
		return
	}
	if upd.SHA256 != "" && !strings.EqualFold(got, strings.TrimSpace(upd.SHA256)) {
		_ = os.Remove(packPath)
		removePackParts(partsDir, upd)
		a.syncStatus("Ошибка: контрольная сумма пакета не совпала")
		walk.MsgBox(a.mw, "Ошибка",
			"Контрольная сумма пакета обновления не совпала.\nОжидалась: "+strings.ToLower(upd.SHA256)+
				"\nПолучена: "+got+"\n\nПакет удалён — запусти обновление снова.",
			walk.MsgBoxIconError)
		return
	}

	// пакет готовится tools/make_update.py и всегда zip; rar здесь означает
	// чужой файл на ссылке — честно отправляем на полную сборку
	kind, kerr := sniffArchive(packPath)
	if kerr != nil || kind != "zip" {
		_ = os.Remove(packPath)
		a.syncStatus("Пакет обновления повреждён — нужна полная сборка.")
		walk.MsgBox(a.mw, "Ошибка",
			"Пакет обновления не читается ("+fmt.Sprint(kerr)+").\n"+
				"Скачай полную сборку: вкладка «ЗАГРУЗКИ» → «СКАЧАТЬ КЛИЕНТ».",
			walk.MsgBoxIconError)
		return
	}

	a.syncStatus("Распаковка обновления (не закрывайте окно)…")
	a.syncProgress(0)
	if xerr := extractZip(packPath, dir, a); xerr != nil {
		a.syncStatus("Ошибка распаковки обновления: " + xerr.Error())
		walk.MsgBox(a.mw, "Ошибка",
			"Не удалось применить обновление: "+xerr.Error()+
				"\n\nСтарый клиент не тронут — можно повторить попытку или скачать полную сборку (вкладка «ЗАГРУЗКИ»).",
			walk.MsgBoxIconError)
		return
	}

	// файлы, удалённые в новой версии, сносим локально
	removeClientFiles(dir, upd.Remove)

	_ = os.Remove(packPath)
	removePackParts(partsDir, upd)
	_ = os.WriteFile(versionFilePath(dir), []byte(m.Version), 0o644)
	a.syncProgress(0)
	a.syncStatus("Готово! Клиент обновлён до версии " + m.Version + ". Вкладка «СЕРВЕРА» → «ИГРАТЬ».")
	walk.MsgBox(a.mw, "Готово",
		"Клиент обновлён до версии "+m.Version+".\nПапка: "+dir+
			"\n\nНапоминаем: для игры нужен запущенный Steam и лицензия Rust.",
		walk.MsgBoxIconInformation)
	go a.refreshServers() // обновить версии и новости
}

// gameLooksRunning — Windows держит запущенный exe закрытым на запись:
// попытка открыть RustClient.exe на запись ловит работающую игру до того,
// как распаковка упадёт на середине.
func gameLooksRunning(dir string) bool {
	exe := filepath.Join(dir, "RustClient.exe")
	if _, err := os.Stat(exe); err != nil {
		return false // клиента здесь нет — проверка не нужна
	}
	f, err := os.OpenFile(exe, os.O_RDWR, 0)
	if err != nil {
		return true // exe есть, но запись закрыта — почти наверняка запущен
	}
	f.Close()
	return false
}

// askCloseGame — диалог «закрой игру» с кнопкой «Повторить».
func askCloseGame(a *App, dir string) {
	a.mw.Synchronize(func() {
		r := walk.MsgBox(a.mw, "Обновление клиента",
			"Похоже, Rust сейчас запущен — обновить папку игры не получится.\n"+
				"Закрой игру и нажми «Повторить» (или «Отмена», чтобы обновиться позже).",
			walk.MsgBoxRetryCancel|walk.MsgBoxIconWarning)
		if r == walk.DlgCmdRetry {
			time.Sleep(2 * time.Second) // Windows отпускает файлы не мгновенно
		}
	})
}

// removeClientFiles — удалить из папки клиента пути из секции remove.
// Пути относительные; выход за пределы папки и абсолютные пути игнорируются.
func removeClientFiles(dir string, rels []string) {
	for _, rel := range rels {
		rel = strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
		if rel == "" || strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) {
			continue
		}
		if strings.HasPrefix(filepath.Clean("/"+rel), "/..") {
			continue // «..» в пути — пропуск
		}
		_ = os.Remove(filepath.Join(dir, filepath.FromSlash(rel)))
	}
}

// removePackParts — убрать части пакета из общей папки частей (там же могут
// лежать части полной сборки — их не трогаем, чистим только файлы пакета).
func removePackParts(partsDir string, upd *manifestUpdate) {
	for _, p := range upd.Parts {
		_ = os.Remove(filepath.Join(partsDir, filepath.Base(p.File)))
	}
}
