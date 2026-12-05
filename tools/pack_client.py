#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
pack_client.py — нарезка архива клиента Rust 263 на части для GitHub Releases
и генерация manifest.json для лаунчера.

Зачем: GitHub Releases принимает файлы не больше 2 ГБ, поэтому архив клиента
(~22 ГБ) режется на части. Лаунчер (launcher-src/manifest.go) качает части по
списку из client-manifest.json, проверяет SHA-256 каждой части и всего архива,
склеивает и распаковывает. Обновление игроки получают сразу после публикации
релиза (событийно, без расписания).

Режимы:
  1) Нарезка архива (на своём ПК, где лежит rust_client_263.rar):
       python3 pack_client.py pack --input "D:\\rust\\rust_client_263.rar" --version 263
     Результат: папка release_client-<версия>/ с частями *.001…*.NNN и manifest.json.

  2) Проставить URL-ы частей в готовом manifest.json (если хочешь залить его
     в репозиторий вручную):
       python3 pack_client.py urls --manifest release_client-263/manifest.json \
           --urls https://github.com/WISE321/rust263-files/releases/download/client-263/

  3) Запасной путь после публикации релиза (когда workflow «Манифест клиента»
     не подключён): скачать manifest.json из релиза, проставить URL-ы и
     собрать client-manifest.json для корня репозитория:
       python3 pack_client.py publish-manifest client-263
     Готовый client-manifest.json появится в текущей папке — закинь его в корень
     репозитория (или попроси ассистента запушить через GitHub-плагин).

Как выложить клиент (событийное обновление, ~5 минут):
  1. Установи gh (https://cli.github.com) и войди: gh auth login
  2. gh release create client-<версия> --draft --title "Клиент <версия>" --notes "Обновление клиента"
  3. gh release upload client-<версия> release_client-<версия>/* --clobber
  4. gh release edit client-<версия> --draft=false   <-- после этого у игроков
     при следующем запуске лаунчера появится «доступна новая версия клиента»
  5. Если workflow не подключён: python3 pack_client.py publish-manifest client-<версия>
     и запушь полученный client-manifest.json (либо попроси ассистента).

Части грузятся в ЧЕРНОВИК релиза, и только потом релиз публикуется — чтобы
событие published сработало один раз, уже с загруженными файлами.
"""

import argparse
import datetime
import hashlib
import json
import os
import sys
import urllib.request

REPO = "WISE321/rust263-files"
DEFAULT_PART_MB = 1900  # лимит GitHub Releases — 2 ГБ, берём запас
BUF = 8 * 1024 * 1024


def human_gb(n: int) -> str:
    return f"{n / 1024 / 1024 / 1024:.2f} ГБ"


def split_archive(input_path: str, out_dir: str, part_bytes: int) -> (list, dict):
    """Режет архив на части, считает SHA-256 каждой части и всего файла за один проход."""
    os.makedirs(out_dir, exist_ok=True)
    base = os.path.basename(input_path)
    total = os.path.getsize(input_path)
    print(f"Архив: {input_path} ({human_gb(total)})")
    print(f"Нарезка на части по {human_gb(part_bytes)} в {out_dir}/ …")

    whole = hashlib.sha256()
    parts = []
    idx = 1
    part_name = f"{base}.{idx:03d}"
    part_path = os.path.join(out_dir, part_name)
    out = open(part_path, "wb")
    ph = hashlib.sha256()
    written = 0
    done = 0
    last_pct = -1
    with open(input_path, "rb") as src:
        while True:
            chunk = src.read(BUF)
            if not chunk:
                break
            whole.update(chunk)
            ph.update(chunk)
            out.write(chunk)
            written += len(chunk)
            done += len(chunk)
            pct = done * 100 // total
            if pct != last_pct and pct % 2 == 0:
                print(f"\r{pct}%  ({human_gb(done)} из {human_gb(total)})", end="", flush=True)
                last_pct = pct
            if written >= part_bytes:
                out.close()
                parts.append({"file": part_name, "size": written, "sha256": ph.hexdigest(), "url": ""})
                print(f"\rчасть {part_name}: {human_gb(written)} — готова ({ph.hexdigest()[:12]}…)")
                idx += 1
                part_name = f"{base}.{idx:03d}"
                part_path = os.path.join(out_dir, part_name)
                out = open(part_path, "wb")
                ph = hashlib.sha256()
                written = 0
    out.close()
    if written > 0:
        parts.append({"file": part_name, "size": written, "sha256": ph.hexdigest(), "url": ""})
        print(f"\rчасть {part_name}: {human_gb(written)} — готова ({ph.hexdigest()[:12]}…)")
    else:
        # Размер архива попал ровно на границу частей: пустая хвостовая часть
        # не нужна — удаляем файл и не включаем в манифест.
        os.remove(part_path)
    return parts, {"size": total, "sha256": whole.hexdigest()}


def cmd_pack(args):
    if not os.path.isfile(args.input):
        sys.exit(f"Файл не найден: {args.input}")
    out_dir = args.out_dir or f"release_{args.tag}"
    part_bytes = args.part_size * 1024 * 1024
    parts, whole = split_archive(args.input, out_dir, part_bytes)
    manifest = {
        "version": args.version,
        "archive": os.path.basename(args.input),
        "size": whole["size"],
        "sha256": whole["sha256"],
        "parts": parts,
        "updated": datetime.date.today().isoformat(),
    }
    mpath = os.path.join(out_dir, "manifest.json")
    with open(mpath, "w", encoding="utf-8") as f:
        json.dump(manifest, f, ensure_ascii=False, indent=2)
    print()
    print(f"Готово: {len(parts)} частей в {out_dir}/")
    print(f"Манифест: {mpath}")
    print()
    print("Дальше (событийное обновление):")
    print(f"  1) gh release create {args.tag} --draft --title \"Клиент {args.version}\" --notes \"Обновление клиента\"")
    print(f"  2) gh release upload {args.tag} {out_dir}/* --clobber")
    print(f"  3) gh release edit {args.tag} --draft=false")
    if not args.skip_publish_hint:
        print(f"  4) python3 {os.path.basename(__file__)} publish-manifest {args.tag}")
    print("     (п.4 нужен только если workflow «Манифест клиента» не подключён)")


def cmd_urls(args):
    with open(args.manifest, "r", encoding="utf-8") as f:
        m = json.load(f)
    for p in m.get("parts", []):
        p["url"] = args.urls + p["file"]
    with open(args.manifest, "w", encoding="utf-8") as f:
        json.dump(m, f, ensure_ascii=False, indent=2)
    print(f"URL-ы проставлены ({args.urls}), частей: {len(m.get('parts', []))}")


def cmd_publish_manifest(args):
    """Запасной путь: скачать manifest.json из опубликованного релиза и собрать
    client-manifest.json для корня репозитория (то, что делает workflow)."""
    tag = args.tag
    url = f"https://github.com/{REPO}/releases/download/{tag}/manifest.json"
    print(f"Скачиваю {url} …")
    try:
        with urllib.request.urlopen(url, timeout=60) as r:
            m = json.loads(r.read().decode("utf-8"))
    except Exception as e:
        sys.exit(f"Не удалось скачать manifest.json из релиза {tag}: {e}\n"
                 f"Проверь, что релиз ОПУБЛИКОВАН (не черновик) и manifest.json приложен.")
    base = f"https://github.com/{REPO}/releases/download/{tag}/"
    for p in m.get("parts", []):
        p["url"] = base + p["file"]
    m["updated"] = datetime.date.today().isoformat()
    m.pop("note", None)
    out = args.out or "client-manifest.json"
    with open(out, "w", encoding="utf-8") as f:
        json.dump(m, f, ensure_ascii=False, indent=2)
    version = m.get("version") or tag.removeprefix("client-")
    print()
    print(f"Готово: {out} (версия {version}, частей {len(m.get('parts', []))})")
    print("Дальше — одно из двух:")
    print(f"  а) закинь {out} в корень репозитория (Add file → Upload), и в servers.json поменяй")
    print(f"     clientVersion на \"{version}\";")
    print("  б) попроси ассистента: «запуши client-manifest.json и clientVersion из релиза " + tag + "».")
    print()
    print("Пример содержимого для servers.json:")
    print(json.dumps({"clientVersion": version}, ensure_ascii=False))


def main():
    ap = argparse.ArgumentParser(description="Нарезка клиента Rust 263 + манифест для лаунчера")
    sub = ap.add_subparsers(dest="cmd", required=True)

    p1 = sub.add_parser("pack", help="нарезать архив и сделать manifest.json")
    p1.add_argument("--input", required=True, help="путь к архиву клиента (rar/zip)")
    p1.add_argument("--version", required=True, help="версия клиента, напр. 263 или 264")
    p1.add_argument("--tag", default=None, help="тег релиза (по умолчанию client-<версия>)")
    p1.add_argument("--out-dir", default=None, help="папка для частей (по умолчанию release_<тег>)")
    p1.add_argument("--part-size", type=int, default=DEFAULT_PART_MB, help="размер части в МБ (по умолчанию 1900)")
    p1.add_argument("--skip-publish-hint", action="store_true")
    p1.set_defaults(func=cmd_pack, tag=None)

    p2 = sub.add_parser("urls", help="проставить URL-ы частей в manifest.json")
    p2.add_argument("--manifest", required=True)
    p2.add_argument("--urls", required=True, help="базовый URL релиза, оканчивающийся на /")
    p2.set_defaults(func=cmd_urls)

    p3 = sub.add_parser("publish-manifest", help="собрать client-manifest.json из опубликованного релиза")
    p3.add_argument("--tag", required=True, help="тег релиза, напр. client-263")
    p3.add_argument("--out", default=None, help="куда писать (по умолчанию client-manifest.json)")
    p3.set_defaults(func=cmd_publish_manifest)

    args = ap.parse_args()
    if args.cmd == "pack":
        if not args.tag:
            args.tag = f"client-{args.version}"
        args.skip_publish_hint = False
    args.func(args)


if __name__ == "__main__":
    main()
