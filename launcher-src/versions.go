package main

import (
	"strconv"
	"strings"
)

// versionNewer — true, если метка версии a НОВЕЕ b (числовые сегменты через
// точку: «263.1» новее «263», «263.2» новее «263.1», «263.0» равна «263»).
// Нужно, чтобы лаунчер не звал игрока «назад»: если установленная метка новее
// серверной clientVersion (админ откатил ошибочную метку или игрок успел
// скачать сборку с опережающей меткой), предложение «обновиться» превратилось
// бы в перекачку ~22 ГБ тех же самых файлов. Нечисловые и кривые метки «новее»
// не считаются: для них действует прежнее сравнение на неравенство.
func versionNewer(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" || a == b {
		return false
	}
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		av, bv := 0, 0
		if i < len(as) {
			v, err := strconv.Atoi(strings.TrimSpace(as[i]))
			if err != nil {
				return false // нечисловой сегмент — не берёмся сравнивать
			}
			av = v
		}
		if i < len(bs) {
			v, err := strconv.Atoi(strings.TrimSpace(bs[i]))
			if err != nil {
				return false
			}
			bv = v
		}
		if av != bv {
			return av > bv
		}
	}
	return false
}
