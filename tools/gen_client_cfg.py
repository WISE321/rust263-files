#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
gen_client_cfg.py — генерация cfg/client.cfg, вшиваемого в САМ КЛИЕНТ
(tools/client-optimization/client.cfg), из пресетов графики лаунчера
(launcher-src/gfx.go).

Зачем: оптимизация должна жить не только в лаунчере, но и в самом клиенте —
свежая сборка (или патч, tools/make_update.py) кладёт cfg/client.cfg прямо в
папку игры. Значения берутся из пресета «Средняя — баланс» gfx.go, поэтому
клиент и лаунчер настраивают игру ОДНИМИ И ТЕМИ ЖЕ convars: всё, что есть в
cfg, игрок может менять и в настройках самой игры (это её родные ползунки),
и в НАСТРОЙКАХ лаунчера.

Как это работает: скрипт ПАРСИТ таблицу gfxSettings из launcher-src/gfx.go
(id, cvars, low/medium/high) и повторяет правило сборки пресетов из init():
каждая настройка с непустым значением попадает во все три пресета всеми
своими cvars (алиасы старых имён convars пишутся тем же значением). Итог —
отсортированные строки «convar значение», как их пишет сам лаунчер
(writeClientCfg) и как их понимает консоль игры.

Режимы:
  python3 tools/gen_client_cfg.py            — сгенерировать client.cfg заново
  python3 tools/gen_client_cfg.py --check    — только сверить с gfx.go
                                               (код возврата 1 = разошёлся)

Когда запускать: ПОСЛЕ любого изменения пресетов в gfx.go — cfg вшивается в
клиента и не должен расходиться с пресетом лаунчера. make_update.py при
сборке патча берёт именно этот файл (и сам напомнит, если --check падает).

Только стандартная библиотека Python 3.8+.
"""

import argparse
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
GFX_GO = os.path.join(ROOT, "launcher-src", "gfx.go")
OUT_CFG = os.path.join(ROOT, "tools", "client-optimization", "client.cfg")

# ВАЖНО: в самом client.cfg НЕТ комментариев — консоль игры исполняет каждую
# строку файла как команду, и служебные строки давали бы шум «unknown command»
# в F1-консоли при запуске. Описание файла живёт здесь и в docs/DEPLOY.md.


def parse_gfx_settings():
    """[(id, cvars, low, medium, high)] из таблицы gfxSettings в gfx.go."""
    with open(GFX_GO, "r", encoding="utf-8") as f:
        src = f.read()
    m = re.search(r"var gfxSettings = \[\]gfxSetting\{(.*?)\n\}", src, re.S)
    if not m:
        sys.exit("Не нашёл таблицу gfxSettings в " + GFX_GO)
    body = m.group(1)
    out = []
    # каждая запись начинается с «{id: "..."» — режем по ним
    starts = [mm.start() for mm in re.finditer(r'\{id: "', body)]
    starts.append(len(body))
    for i in range(len(starts) - 1):
        chunk = body[starts[i]:starts[i + 1]]
        cid = re.match(r'\{id: "([^"]+)"', chunk).group(1)
        cm = re.search(r"cvars: \[\]string\{([^}]*)\}", chunk)
        if not cm:
            sys.exit(f"Запись {cid}: нет списка cvars")
        cvars = re.findall(r'"([^"]+)"', cm.group(1))
        if not cvars:
            sys.exit(f"Запись {cid}: пустой список cvars")
        vals = {}
        for key in ("low", "medium", "high"):
            vm = re.search(r'\b%s: "([^"]*)"' % key, chunk)
            vals[key] = vm.group(1) if vm else ""
        out.append((cid, cvars, vals["low"], vals["medium"], vals["high"]))
    if not out:
        sys.exit("Таблица gfxSettings пуста?")
    return out


def preset_map(preset):
    """Карта convar->значение для пресета (то же правило, что init() в gfx.go)."""
    if preset not in ("low", "medium", "high"):
        sys.exit(f"Неизвестный пресет: {preset}")
    vals = {}
    for cid, cvars, low, medium, high in parse_gfx_settings():
        v = {"low": low, "medium": medium, "high": high}[preset]
        if v == "":
            continue  # персональная настройка — в пресет не входит
        for c in cvars:
            vals[c] = v
    return vals


def cfg_lines(vals):
    return "".join(k + " " + vals[k] + "\n" for k in sorted(vals))


def parse_cfg(path):
    got = {}
    with open(path, "r", encoding="utf-8") as f:
        for n, line in enumerate(f, 1):
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            parts = line.split(None, 1)
            if len(parts) != 2:
                sys.exit(f"{path}:{n}: строка без значения: {line!r}")
            got[parts[0].lower()] = parts[1]
    return got


def main():
    ap = argparse.ArgumentParser(description="cfg клиента из пресетов gfx.go")
    ap.add_argument("--preset", default="medium", choices=["low", "medium", "high"],
                    help="пресет-база для client.cfg (по умолчанию medium)")
    ap.add_argument("--check", action="store_true",
                    help="не писать файл, только сверить с gfx.go")
    args = ap.parse_args()

    want = preset_map(args.preset)
    if args.check:
        if not os.path.isfile(OUT_CFG):
            print(f"НЕТ ФАЙЛА: {OUT_CFG} — запусти gen_client_cfg.py без --check")
            sys.exit(1)
        got = parse_cfg(OUT_CFG)
        bad = 0
        for k in sorted(set(want) | set(got)):
            w, g = want.get(k), got.get(k)
            if w != g:
                print(f"  расходится: {k}: в cfg {g!r}, в пресете {args.preset} {w!r}")
                bad += 1
        if bad:
            print(f"client.cfg разошёлся с gfx.go ({bad} строк) — перегенерируй: "
                  f"python3 tools/gen_client_cfg.py")
            sys.exit(1)
        print(f"OK: {OUT_CFG} совпадает с пресетом {args.preset} ({len(want)} convars)")
        return

    os.makedirs(os.path.dirname(OUT_CFG), exist_ok=True)
    with open(OUT_CFG, "w", encoding="utf-8", newline="\n") as f:
        f.write(cfg_lines(want))
    print(f"Готово: {OUT_CFG} — пресет {args.preset}, convars: {len(want)}")


if __name__ == "__main__":
    main()
