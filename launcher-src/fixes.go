package main

import (
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// ---------------------------------------------------------------- Windows-фиксы

// Известные системные причины фризов и низкого FPS в Rust и их лечение:
//  1. Ноутбуки с двумя видеокартами: игра стартует на встроенной карте.
//     Лечится настройкой «Высокопроизводительный GPU» для RustClient.exe
//     (HKCU\Software\Microsoft\DirectX\UserGpuPreferences, GpuPreference=2).
//  2. «Оптимизации полного экрана» Windows 10/11 превращают эксклюзивный
//     фуллскрин в композитный (borderless): +задержка, просадки FPS.
//     Отключается для конкретного exe через AppCompatFlags\Layers
//     (DISABLEDXMAXIMIZEDWINDOWEDMODE).
//  3. Игра в фоновом потоке ОС: высокий приоритет процесса помогает, когда
//     параллельно открыты браузер/Discord (ставится при запуске игры).
//
// Всё пишется в HKCU — права администратора не нужны и всё обратимо.

const (
	regGPUPref = `Software\Microsoft\DirectX\UserGpuPreferences`
	regLayers  = `Software\Microsoft\Windows NT\CurrentVersion\AppCompatFlags\Layers`

	gpuPrefValue = "GpuPreference=2;"                 // «Высокопроизводительный GPU»
	fsoOffValue  = "~ DISABLEDXMAXIMIZEDWINDOWEDMODE" // без «оптимизаций fullscreen»
)

// regGetValue — строковое значение из HKCU ("" и false, если нет).
func regGetValue(path, name string) (string, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return "", false
	}
	return v, true
}

// regSetValue — записать строковое значение в HKCU (ключ создаётся).
func regSetValue(path, name, value string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(name, value)
}

// regDeleteValue — удалить значение (отсутствующее не считается ошибкой).
func regDeleteValue(path, name string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return nil // нет ключа — удалять нечего
	}
	defer k.Close()
	if err := k.DeleteValue(name); err != nil {
		return nil // нет значения — цель достигнута
	}
	return nil
}

// gpuPrefActive — включён ли фикс «производительный GPU» для exe.
func gpuPrefActive(exe string) bool {
	v, ok := regGetValue(regGPUPref, exe)
	return ok && strings.Contains(v, "GpuPreference=2")
}

// setGPUPreference — включить/выключить производительный GPU для exe.
func setGPUPreference(exe string, on bool) error {
	if on {
		return regSetValue(regGPUPref, exe, gpuPrefValue)
	}
	return regDeleteValue(regGPUPref, exe)
}

// fsoActive — отключены ли «оптимизации полного экрана» для exe.
func fsoActive(exe string) bool {
	v, ok := regGetValue(regLayers, exe)
	return ok && strings.Contains(v, "DISABLEDXMAXIMIZEDWINDOWEDMODE")
}

// setFSO — включить/выключить «оптимизации полного экрана» для exe
// (on = вернуть оптимизации, off = отключить, что нам и нужно).
func setFSO(exe string, disabled bool) error {
	if disabled {
		return regSetValue(regLayers, exe, fsoOffValue)
	}
	return regDeleteValue(regLayers, exe)
}

// setHighPriority — повысить приоритет процесса игры до High. Тихо
// игнорируется, если Windows отказала (права/антивирус) — это оптимизация,
// а не обязательный шаг.
func setHighPriority(pid int) {
	h, err := windows.OpenProcess(
		windows.PROCESS_SET_INFORMATION|windows.PROCESS_QUERY_LIMITED_INFORMATION,
		false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	_ = windows.SetPriorityClass(h, windows.HIGH_PRIORITY_CLASS)
}
