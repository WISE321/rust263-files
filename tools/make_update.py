#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
make_update.py — инкрементальные обновления клиента Rust 263: патч вместо
перекачивания ~22 ГБ.

Лаунчер (launcher-src/updatepack.go) умеет обновлять УСТАНОВЛЕННЫЙ клиент по
патч-пакету из секции «update» в client-manifest.json: качается zip только с
новыми/изменившимися файлами и распаковывается поверх. Игрокам без клиента
(или с другой версией) по-прежнему предлагается полная сборка из «parts».

Этот скрипт сравнивает ДВЕ ПАПКИ КЛИЕНТА по SHA-256 каждого файла и готовит
всё нужное для релиза:

  1) diff — собрать патч-пакет:
       python tools/make_update.py diff --old-dir "D:\\rust\\Rust263" --new-dir "D:\\rust\\Rust263_new" --version 264
     Результат в out_update/:
       update_263_to_264.zip            — патч (если >1.9 ГБ — части .001, .002…)
       update-manifest.json             — секция «update» для client-manifest.json
       README-ЗАЛИВКА.txt               — шпаргалка по публикации

  2) merge — влить готовую секцию «update» в манифест полной сборки:
       python tools/make_update.py merge --full release_client-264/manifest.json \
           --update out_update/update-manifest.json --tag client-264
     Результат: client-manifest.json — закинь в корень репозитория
     (или попроси ассистента).

Как выглядит обновление у игрока: при запуске лаунчер видит новую версию в
servers.json, показывает «Доступна новая версия клиента», а при подтверждении
скачивает ПАТЧ (его размер и SHA-256 — в секции update), распаковывает поверх
папки клиента, удаляет файлы из «remove» и пишет новую метку версии.
Полная сборка по «parts» остаётся запасным путём: свежие игроки и те, у кого
версия не совпала с update.from, качают её как раньше.

Только стандартная библиотека Python 3.8+. Файлы клиента не изменяются.
"""

import argparse
import datetime
import fnmatch
import hashlib
import json
import os
import sys
import zipfile

REPO = "WISE321/rust263-files"
DEFAULT_PART_MB = 1900  # лимит GitHub Releases — 2 ГБ, берём запас
BUF = 8 * 1024 * 1024

# Мусор, который не должен попадать в патч: метку версии лаунчер пишет сам,
# логи/дампы — локальные артефакты игрока.
DEFAULT_EXCLUDES = [
    "client_version.txt",
    "output_logs/*",
    "*.dmp",
    "*.log",
    "Rust263_parts/*",
    "Rust263_update.download",
]


def human(n: int) -> str:
    if n >= 1024 ** 3:
        return f"{n / 1024 ** 3:.2f} ГБ"
    if n >= 1024 ** 2:
        return f"{n / 1024 ** 2:.1f} МБ"
    return f"{n / 1024:.0f} КБ"


def sha256_file(path: str) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        while True:
            chunk = f.read(BUF)
            if not chunk:
                break
            h.update(chunk)
    return h.hexdigest()


def excluded(rel: str, patterns) -> bool:
    rel = rel.replace("\\", "/")
    for pat in patterns:
        if fnmatch.fnmatch(rel, pat) or fnmatch.fnmatch(rel.lower(), pat.lower()):
            return True
        # паттерны вида "dir/*" должны отсекать и саму папку
        if pat.endswith("/*") and rel.lower().startswith(pat[:-1].lower()):
            return True
    return False


def scan_dir(root: str, patterns):
    """Относительный путь -> (размер, sha256) по всем файлам папки."""
    out = {}
    root = os.path.abspath(root)
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames.sort()
        for name in sorted(filenames):
            full = os.path.join(dirpath, name)
            rel = os.path.relpath(full, root).replace("\\", "/")
            if excluded(rel, patterns):
                continue
            if not os.path.isfile(full):  # симлинки и пропавшее пропускаем
                continue
            size = os.path.getsize(full)
            out[rel] = (size, sha256_file(full))
    return out


def read_version_marker(client_dir: str) -> str:
    p = os.path.join(client_dir, "client_version.txt")
    try:
        with open(p, "r", encoding="utf-8") as f:
            v = f.read().strip()
            if v:
                return v
    except OSError:
        pass
    return ""


def build_patch(old_dir, new_dir, version, from_version, out_dir, part_mb, tag, extra_excludes):
    patterns = DEFAULT_EXCLUDES + list(extra_excludes)
    if not os.path.isdir(old_dir):
        sys.exit(f"Папка старого клиента не найдена: {old_dir}")
    if not os.path.isdir(new_dir):
        sys.exit(f"Папка нового клиента не найдена: {new_dir}")
    if from_version == version:
        sys.exit(f"--from-version ({from_version}) совпадает с --version ({version}): "
                 f"патч «в себя же» бессмысленен — лаунчер такую секцию игнорирует. "
                 f"Проверь аргументы.")

    print(f"Старая папка: {old_dir}")
    print(f"Новая папка:  {new_dir}")
    print("Индексация файлов (SHA-256)…")
    old_files = scan_dir(old_dir, patterns)
    new_files = scan_dir(new_dir, patterns)
    print(f"  старых файлов: {len(old_files)}, новых: {len(new_files)}")

    changed = []
    removed = []
    for rel, (size, digest) in sorted(new_files.items()):
        o = old_files.get(rel)
        if o is None or o[1] != digest:
            changed.append(rel)
    for rel in sorted(old_files.keys()):
        if rel not in new_files:
            removed.append(rel)

    if not changed and not removed:
        sys.exit("Папки идентичны (по SHA-256): патч не нужен. Проверь, ту ли новую папку указал.")

    os.makedirs(out_dir, exist_ok=True)
    base_name = f"update_{from_version}_to_{version}"
    zip_path = os.path.join(out_dir, base_name + ".zip")
    total_new = sum(new_files[r][0] for r in changed)
    print(f"Изменилось/добавилось файлов: {len(changed)} ({human(total_new)}), удалится: {len(removed)}")
    print(f"Сборка патча {zip_path} …")

    with zipfile.ZipFile(zip_path, "w", zipfile.ZIP_DEFLATED) as z:
        for i, rel in enumerate(changed):
            z.write(os.path.join(new_dir, rel), arcname=rel)
            if (i + 1) % 200 == 0:
                print(f"\r  упаковано {i + 1}/{len(changed)}", end="", flush=True)
    print()

    whole_sha = sha256_file(zip_path)
    whole_size = os.path.getsize(zip_path)

    # GitHub Releases принимает файлы не больше 2 ГБ — крупный патч режем на части
    parts = []
    if whole_size <= part_mb * 1024 * 1024:
        name = base_name + ".zip"
        parts.append({"file": name, "size": whole_size, "sha256": whole_sha, "url": ""})
    else:
        print(f"Патч больше {part_mb} МБ — режу на части…")
        part_bytes = part_mb * 1024 * 1024
        idx, written = 1, 0
        ph = hashlib.sha256()
        part_name = f"{base_name}.zip.{idx:03d}"
        out = open(os.path.join(out_dir, part_name), "wb")
        done = 0
        with open(zip_path, "rb") as src:
            while True:
                # читаем ровно до границы части: части одинакового размера,
                # а не «размер части + до 8 МБ» из-за большого буфера
                chunk = src.read(min(BUF, part_bytes - written))
                if not chunk:
                    break
                ph.update(chunk)
                out.write(chunk)
                written += len(chunk)
                done += len(chunk)
                if written >= part_bytes:
                    out.close()
                    parts.append({"file": part_name, "size": written, "sha256": ph.hexdigest(), "url": ""})
                    print(f"  часть {part_name}: {human(written)}")
                    idx += 1
                    written = 0
                    ph = hashlib.sha256()
                    part_name = f"{base_name}.zip.{idx:03d}"
                    out = open(os.path.join(out_dir, part_name), "wb")
        out.close()
        if written > 0:
            parts.append({"file": part_name, "size": written, "sha256": ph.hexdigest(), "url": ""})
            print(f"  часть {part_name}: {human(written)}")
        else:
            # размер попал ровно на границу частей: пустой хвост не нужен
            try:
                os.remove(os.path.join(out_dir, part_name))
            except OSError:
                pass
        os.remove(zip_path)  # остаёмся только с частями — цельный файл не нужен

    manifest = {
        "from": from_version,
        "version": version,
        "size": whole_size,
        "sha256": whole_sha,
        "parts": parts,
        "remove": removed,
    }
    mpath = os.path.join(out_dir, "update-manifest.json")
    with open(mpath, "w", encoding="utf-8") as f:
        json.dump(manifest, f, ensure_ascii=False, indent=2)

    if tag:
        base = f"https://github.com/{REPO}/releases/download/{tag}/"
        for p in parts:
            p["url"] = base + p["file"]
        with open(mpath, "w", encoding="utf-8") as f:
            json.dump(manifest, f, ensure_ascii=False, indent=2)

    note = os.path.join(out_dir, "README-ЗАЛИВКА.txt")
    with open(note, "w", encoding="utf-8") as f:
        f.write(f"""ПАТЧ-ПАКЕТ {from_version} -> {version}
=============================={"=" * (len(from_version) + len(version) + 3)}

Файлы здесь:
  * {parts[0]['file']}{' + ещё части' if len(parts) > 1 else ''} — сам патч ({human(whole_size)})
  * update-manifest.json — секция «update» для client-manifest.json

Что делать (событийное обновление):
  1. Собери и залей ПОЛНУЮ сборку новой версии как обычно
     (tools/pack_client.py pack + gh release create/upload + публикация).
  2. В ТОТ ЖЕ релиз добавь части патча:
       gh release upload client-{version} "{out_dir}/{parts[0]['file']}" --clobber
  3. Обнови client-manifest.json в корне репозитория:
       python tools/make_update.py merge --full release_client-{version}/manifest.json \\
           --update "{out_dir}/update-manifest.json" --tag client-{version}
     полученный client-manifest.json закинь в корень репо
     (или попроси ассистента: «запуши client-manifest.json с патчем {from_version}->{version}»).
  4. В servers.json поменяй clientVersion на "{version}" (workflow делает это сам).

После публикации игроки с установленной версией {from_version} получат предложение
обновления и скачают только {human(whole_size)} вместо ~22 ГБ.
Игроки с другой версией (или без клиента) увидят полную сборку, как раньше.
""")
    print()
    print(f"Готово: {mpath}")
    print(f"Патч: {human(whole_size)} (изменённых файлов: {len(changed)}, удалённых: {len(removed)})")
    print(f"Подсказки: {note}")
    if not tag:
        print("URL-ы частей не проставлены — при заливке укажи --tag client-<версия> (режим merge проставит сам).")


def merge_manifests(full_path, update_path, tag, out_path):
    with open(full_path, "r", encoding="utf-8") as f:
        m = json.load(f)
    with open(update_path, "r", encoding="utf-8") as f:
        upd = json.load(f)

    if tag:
        base = f"https://github.com/{REPO}/releases/download/{tag}/"
        for p in m.get("parts", []):
            p["url"] = base + p["file"]
        for p in upd.get("parts", []):
            p["url"] = base + p["file"]

    # Версию берём из секции update (режим diff пишет её для НОВОЙ сборки):
    # базовый манифест может оказаться старым — например, asset manifest.json
    # в релизе client-263 остался от версии 263, когда актуальной уже 263.1.
    # Слияние с таким «уезжает» версией назад: лаунчер сравнит установленную
    # версию с 263, решит «обновления нет», и уведомление с патчем не увидит
    # никто. Поэтому update.version — авторитет.
    upd_version = upd.get("version") or m.get("version")
    if m.get("version") != upd_version:
        print(f"  внимание: версия базового манифеста ({m.get('version')}) не совпадает "
              f"с версией патча ({upd_version}) — беру версию патча: {upd_version}")
        m["version"] = upd_version
    if upd.get("from") == m.get("version"):
        sys.exit(f"Секция update обновляет версию {upd.get('from')} в неё же "
                 f"({m.get('version')}) — лаунчер такую секцию игнорирует («обновление "
                 f"в себя же»). Проверь --from-version/--version.")

    upd.pop("version", None)  # версия задаётся верхним полем манифеста
    m["update"] = upd
    m["updated"] = datetime.date.today().isoformat()

    with open(out_path, "w", encoding="utf-8") as f:
        json.dump(m, f, ensure_ascii=False, indent=2)
    print(f"Готово: {out_path}")
    print(f"  версия: {m.get('version')}, частей полной сборки: {len(m.get('parts', []))}, "
          f"патч {upd.get('from')} -> {m.get('version')}: {human(upd.get('size', 0))}, "
          f"удалить файлов: {len(upd.get('remove', []))}")
    print("Закинь этот файл в корень репозитория (или попроси ассистента), "
          "и в servers.json поставь clientVersion = \"%s\"." % m.get("version"))


def main():
    ap = argparse.ArgumentParser(description="Инкрементальные обновления клиента Rust 263")
    sub = ap.add_subparsers(dest="cmd", required=True)

    p1 = sub.add_parser("diff", help="собрать патч-пакет по двум папкам клиента")
    p1.add_argument("--old-dir", required=True, help="папка ТЕКУЩЕЙ опубликованной сборки")
    p1.add_argument("--new-dir", required=True, help="папка НОВОЙ сборки")
    p1.add_argument("--version", required=True, help="новая версия, напр. 264")
    p1.add_argument("--from-version", default=None,
                    help="версия, с которой обновляем (по умолчанию — метка в old-dir/client_version.txt, иначе 263)")
    p1.add_argument("--out-dir", default="out_update", help="куда складывать (по умолчанию out_update)")
    p1.add_argument("--part-size", type=int, default=DEFAULT_PART_MB, help="размер части в МБ (по умолчанию 1900)")
    p1.add_argument("--tag", default=None, help="тег релиза (напр. client-264) — сразу проставить URL-ы")
    p1.add_argument("--exclude", action="append", default=[], help="доп. маска исключения (можно несколько раз)")

    p2 = sub.add_parser("merge", help="влить секцию update в манифест полной сборки")
    p2.add_argument("--full", required=True,
                    help="манифест полной сборки: для ретро-патча в существующий релиз — "
                         "актуальный client-manifest.json из корня репо, для нового релиза — "
                         "manifest.json из release_client-*")
    p2.add_argument("--update", required=True, help="update-manifest.json из режима diff")
    p2.add_argument("--tag", default=None, help="тег релиза для проставления URL-ов")
    p2.add_argument("--out", default="client-manifest.json", help="куда писать (по умолчанию client-manifest.json)")

    args = ap.parse_args()
    if args.cmd == "diff":
        if args.part_size < 1:
            sys.exit("--part-size должен быть не меньше 1 МБ")
        if not args.tag:
            print("URL-ы частей не проставлены — при заливке укажи --tag client-<версия> "
                  "(или они проставятся сами в режиме merge).")
        from_version = args.from_version or read_version_marker(args.old_dir) or "263"
        build_patch(args.old_dir, args.new_dir, args.version, from_version,
                    args.out_dir, args.part_size, args.tag, args.exclude)
    else:
        merge_manifests(args.full, args.update, args.tag, args.out)


if __name__ == "__main__":
    main()
