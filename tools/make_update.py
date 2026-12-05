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

  1) diff — собрать патч-пакет. --old-dir — папка ТЕКУЩЕЙ опубликованной
     сборки (у админа это обычно D:\\\\rust\\\\rust_client_263 — клиент ДО
     оптимизации), --new-dir — папка НОВОЙ (оптимизированной) сборки:
       python make_update.py diff --old-dir "D:\\\\rust\\\\rust_client_263" --new-dir "D:\\\\rust\\\\Rust263_new" --version 263.1 --from-version 263 --tag client-263
     Если оптимизация делалась прямо в единственной папке, старую сборку
     достают из архива первой публикации (многотомный rust_client_263.rar
     открывается файлом .rar.001) и распаковывают в ЧИСТУЮ папку.
     Результат в out_update/:
       update_263_to_263.1.zip    — патч (если >1.9 ГБ — части .001, .002…)
       update-manifest.json       — секция «update» для client-manifest.json
       changed-files.txt          — что вошло в патч / что удалится
       README-ЗАЛИВКА.txt         — шпаргалка по публикации
     Если в --new-dir нет cfg/client.cfg, туда сам кладётся оптимизация
     (tools/client-optimization/client.cfg, --no-inject-cfg отключает).

  2) apply-cfg — вшить оптимизацию (cfg/client.cfg из tools/client-optimization)
     в папку клиента ПЕРЕД сборкой новой полной сборки (rar пакуй уже после этого;
     режим diff вшивает cfg в патч сам, отдельно запускать не нужно):
       python make_update.py apply-cfg --client-dir "D:\\\\rust\\\\Rust263_new"

  3) merge --push — влить секцию «update» в манифест, закоммитить
     манифест в корень репозитория и поднять clientVersion в servers.json:
       python make_update.py merge --full client-manifest.json --update out_update/update-manifest.json --tag client-263 --push
     Для ретро-патча в существующий релиз --full — актуальный
     client-manifest.json из корня репо; для нового релиза — manifest.json
     из release_client-*. --push нужен `gh auth login` или переменная GH_TOKEN.

Как выглядит обновление у игрока: при запуске лаунчер сравнивает метку версии
в папке клиента (client_version.txt) с clientVersion из servers.json; если
различаются и update.from совпал с установленной версией — всплывает
«Доступна новая версия клиента» с размером ПАТЧА, и по подтверждению качается
только патч. Полная сборка по «parts» остаётся запасным путём.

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

# Оптимизация, вшиваемая в САМ КЛИЕНТ (источник значений — таблица в
# tools/gen_client_cfg.py, перенесена из конфига современного Rust): именно
# этот файл кладётся в патч и в apply-cfg — настройки живут в самой папке
# игры, лаунчер их не трогает.
OPT_CFG = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                       "client-optimization", "client.cfg")
OPT_CFG_URL = (f"https://raw.githubusercontent.com/{REPO}/main/"
               f"tools/client-optimization/client.cfg")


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
    rel = rel.replace("\\\\", "/")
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
            rel = os.path.relpath(full, root).replace("\\\\", "/")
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


def optimized_cfg_text() -> str:
    """Текст cfg/client.cfg, вшиваемого в клиента. Файл лежит рядом со
    скриптом (tools/client-optimization/client.cfg); если make_update.py
    запускали скачанным отдельно (curl -o make_update.py) — скачиваем из
    репозитория."""
    if os.path.isfile(OPT_CFG):
        with open(OPT_CFG, "r", encoding="utf-8") as f:
            return f.read()
    import urllib.request
    print("Файл оптимизации рядом со скриптом не найден — скачиваю из репозитория…")
    with urllib.request.urlopen(OPT_CFG_URL, timeout=20) as r:
        return r.read().decode("utf-8")


def inject_optimized_cfg(client_dir: str) -> str:
    """Вшить cfg/client.cfg в папку клиента. Вернётся 'exists', если файл уже
    совпадает с генерированным; существующий чужой файл бэкапится в .bak
    (результат 'backup'), свежезаписанный — 'written'."""
    import shutil

    cfg_path = os.path.join(client_dir, "cfg", "client.cfg")
    text = optimized_cfg_text()
    backed = False
    if os.path.isfile(cfg_path):
        with open(cfg_path, "r", encoding="utf-8", errors="replace") as f:
            same = f.read() == text
        if same:
            return "exists"
        shutil.copyfile(cfg_path, cfg_path + ".bak")
        backed = True
    os.makedirs(os.path.dirname(cfg_path), exist_ok=True)
    with open(cfg_path, "w", encoding="utf-8", newline="\\n") as f:
        f.write(text)
    return "backup" if backed else "written"


def drive_roots():
    """Корни всех доступных дисков (C:\\\\, D:\\\\…); вне Windows — корень ФС."""
    if os.name != "nt":
        return [os.sep]
    import string
    roots = []
    for letter in string.ascii_uppercase:
        p = letter + ":\\\\"
        try:
            if os.path.isdir(p):
                roots.append(p)
        except OSError:
            pass
    return roots


def find_client_dirs(root: str, depth: int = 2):
    """Папки рядом с root (глубина до depth), в которых лежит RustClient.exe.

    Нужно для подсказки, когда админ указал несуществующий путь: почти всегда
    папка клиента просто называется иначе (rust_client_263, Rust263_new…).
    Сканируем только имена директорий — сотни тысяч файлов клиента не читаем.
    """
    out = []
    root = os.path.abspath(root)
    if depth < 0 or not os.path.isdir(root):
        return out
    try:
        entries = list(os.scandir(root))
    except OSError:
        return out
    for e in entries:
        try:
            if e.is_dir() and os.path.isfile(os.path.join(e.path, "RustClient.exe")):
                out.append(e.path)
        except OSError:
            pass
    if depth > 1:
        for e in entries:
            try:
                if e.is_dir() and not e.name.startswith((".", "$")):
                    out.extend(find_client_dirs(e.path, depth - 1))
            except OSError:
                pass
    return sorted(set(out))


def hint_client_dirs(old_dir: str) -> str:
    """Строка-подсказка: какие папки клиента нашлись рядом с указанным путём,
    а если там пусто — на всех дисках."""
    parent = os.path.dirname(os.path.abspath(old_dir)) or "."
    found = find_client_dirs(parent)
    where = "рядом с " + parent
    if not found:
        # рядом пусто — ищем по корням всех дисков: папка клиента часто лежит
        # в другом месте (например, C:\\rust_client_263), а не рядом с путём,
        # который вписали в команду по памяти
        print("Ищу папки клиента на всех дисках…")
        for root in drive_roots():
            found.extend(find_client_dirs(root, 2))
        found = sorted(set(found))
        where = "на дисках компьютера"
    if not found:
        return ("Папки клиента не нашлись ни рядом с " + parent +
                ", ни на дисках — проверь путь.")
    lines = "\\n".join(f"  - {p}" for p in found[:12])
    more = "" if len(found) <= 12 else "\\n  … и ещё " + str(len(found) - 12)
    return "Папки клиента, найденные " + where + ":\\n" + lines + more


def build_patch(old_dir, new_dir, version, from_version, out_dir, part_mb, tag, extra_excludes, inject_cfg=True):
    patterns = DEFAULT_EXCLUDES + list(extra_excludes)
    if not os.path.isdir(old_dir):
        sys.exit(
            f"Папка старого клиента не найдена: {old_dir}\\n"
            "\\n"
            "--old-dir — это папка ТЕКУЩЕЙ ОПУБЛИКОВАННОЙ сборки (то, что сейчас\\n"
            "качается из релиза), а НЕ папка с оптимизацией. Если твой клиент\\n"
            "лежит в папке rust_client_263 (или как её ещё назвали) — просто\\n"
            "укажи её путь, переименовывать не нужно:\\n"
            f'  python make_update.py diff --old-dir "D:\\\\rust\\\\rust_client_263" --new-dir "{new_dir}" --version {version} --from-version {from_version} --tag client-263\\n'
            "\\n"
            + hint_client_dirs(old_dir) + "\\n"
            "\\n"
            "Если подходящей папки нет — достань старую сборку из архива:\\n"
            "  а) архив остался на диске — распакуй его в ЧИСТУЮ папку\\n"
            "     (многотомный архив открывается файлом .rar.001):\\n"
            f"       rar x D:\\\\rust\\\\rust_client_263.rar {old_dir}\\\\\\n"
            "  б) архива нет — скачай части из релиза и распакуй так же.\\n"
            "\\n"
            "Сравнение идёт по SHA-256 каждого файла: лишние/чужие файлы в старой\\n"
            "папке попадут в список remove патча, поэтому распаковывай в чистую папку\\n"
            "и не указывай старой ту папку, где делалась оптимизация."
        )
    if not os.path.isdir(new_dir):
        sys.exit(
            f"Папка нового клиента не найдена: {new_dir}\\n"
            "\\n"
            "--new-dir — это папка НОВОЙ (оптимизированной) сборки, с которой\\n"
            "сравниваем: обычно это копия клиента, в которой делалась оптимизация\\n"
            "(напр. D:\\\\rust\\\\Rust263_new).\\n"
            "\\n"
            + hint_client_dirs(new_dir)
        )
    if from_version == version:
        sys.exit(f"--from-version ({from_version}) совпадает с --version ({version}): "
                 f"патч «в себя же» бессмысленен — лаунчер такую секцию игнорирует. "
                 f"Проверь аргументы.")
    # папка обязана быть папкой КЛИЕНТА, а не архивом/чужой папкой: без этой
    # проверки diff двух «не-клиентов» молча выдал бы мусорный патч
    for label, d in (("старой (--old-dir)", old_dir), ("новой (--new-dir)", new_dir)):
        if not os.path.isfile(os.path.join(d, "RustClient.exe")):
            nested = find_client_dirs(d, 2)
            if nested:
                hint = "\\nВнутри неё нашлись папки клиента — возможно, нужен один из этих путей:\\n" + "\\n".join(f"  - {p}" for p in nested[:12])
            else:
                hint = "\\nЕсли архив распаковался во вложенную папку — укажи путь до неё."
            sys.exit(
                f"В {label} папке нет RustClient.exe: {d}\\n"
                f"Это не папка клиента (архив? чужая папка?).{hint}"
            )

    # Оптимизация вшивается в САМ КЛИЕНТ: если в новой папке нет cfg/client.cfg,
    # кладём вшиваемый (tools/client-optimization/client.cfg) — cfg
    # попадёт в патч, и игроки получат настройки без переустановки клиента.
    if inject_cfg:
        what = inject_optimized_cfg(new_dir)
        if what == "exists":
            print("cfg/client.cfg в новой папке уже актуален — оставляю как есть.")
        elif what == "backup":
            print("В новую папку положён cfg/client.cfg (прежде бывший сохранён как client.cfg.bak) — он войдёт в патч.")
        else:
            print("В новую папку положён cfg/client.cfg (оптимизация из tools/client-optimization) — он войдёт в патч.")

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

    # список изменений — чтобы перед заливкой глазами проверить состав патча
    lst = os.path.join(out_dir, "changed-files.txt")
    with open(lst, "w", encoding="utf-8") as f:
        f.write("# вошли в патч (новые/изменившиеся файлы)\\n")
        for rel in changed:
            f.write(rel + "\\n")
        if removed:
            f.write("\\n# будут удалены у игрока\\n")
            for rel in removed:
                f.write(rel + "\\n")

    zip_path = os.path.join(out_dir, base_name + ".zip")
    total_new = sum(new_files[r][0] for r in changed)
    print(f"Изменилось/добавилось файлов: {len(changed)} ({human(total_new)}), удалится: {len(removed)}")
    print(f"Список изменений: {lst}")
    print(f"Сборка патча {zip_path} …")

    with zipfile.ZipFile(zip_path, "w", zipfile.ZIP_DEFLATED) as z:
        for i, rel in enumerate(changed):
            z.write(os.path.join(new_dir, rel), arcname=rel)
            if (i + 1) % 200 == 0:
                print(f"\\r  упаковано {i + 1}/{len(changed)}", end="", flush=True)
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

    # шпаргалка под ФАКТИЧЕСКИЙ тег: обычно патч заливается в тот релиз,
    # что назван в --tag (для ретро-патча это старый релиз)
    rel_tag = tag or f"client-{version}"
    retro = bool(tag) and tag != f"client-{version}"
    if len(parts) > 1:
        parts_note = " + ещё части: " + ", ".join(p["file"] for p in parts[1:])
        upload_files = " ".join(f'"{out_dir}/{p["file"]}"' for p in parts)
    else:
        parts_note = ""
        upload_files = f'"{out_dir}/{parts[0]["file"]}"'
    retro_note = ""
    if retro:
        retro_note = (
            f"\\n\\nВАЖНО: тег {rel_tag} не совпадает с client-{version} — это «ретро-патч» "
            f"в СТАРЫЙ релиз. Полная сборка в нём остаётся старой ({from_version}), а метка "
            f"версии станет {version}: клиент, установленный ПОСЛЕ публикации, получит старые "
            f"файлы под новой меткой. Когда будет время — пересобери полную сборку {version} "
            f"(tools/pack_client.py pack) и залей отдельным релизом client-{version}."
        )
    note = os.path.join(out_dir, "README-ЗАЛИВКА.txt")
    with open(note, "w", encoding="utf-8") as f:
        f.write(f"""ПАТЧ-ПАКЕТ {from_version} -> {version}
====================================

Файлы здесь (папка {out_dir}):
  * {parts[0]['file']}{parts_note} — сам патч ({human(whole_size)})
  * update-manifest.json — секция «update» для client-manifest.json
  * changed-files.txt — что вошло в патч и что удалится у игрока

ПУБЛИКАЦИЯ (патч заливается в релиз {rel_tag}):
  1. Залей части патча в релиз:
       gh release upload {rel_tag} {upload_files} --clobber
  2. Влей патч в манифест и закоммить его в корень репозитория:
       curl -o client-manifest.json https://raw.githubusercontent.com/{REPO}/main/client-manifest.json
       python make_update.py merge --full client-manifest.json --update "{out_dir}/update-manifest.json" --tag {rel_tag} --push
      (--push закоммитит client-manifest.json И поднимет clientVersion в servers.json до
       {version}; нужен `gh auth login` или GH_TOKEN. Без --push: закинь готовый
       client-manifest.json в корень репо и подними clientVersion в servers.json руками
       или попроси ассистента.)
  3. servers.json: clientVersion станет "{version}" — merge --push делает это сам.
      Без --push поменяй clientVersion в servers.json руками: пока там стоит старая
      метка, лаунчер молчит и уведомление об обновлении («патч») не приходит никому.

После публикации игроки с установленной версией {from_version} при запуске
лаунчера получат «Доступна новая версия клиента» с размером ПАТЧА
({human(whole_size)}) и скачают только изменённые файлы вместо ~22 ГБ.
Игроки с другой версией (или без клиента) увидят полную сборку, как раньше.{retro_note}
""")
    print()
    print(f"Готово: {mpath}")
    print(f"Патч: {human(whole_size)} (изменённых файлов: {len(changed)}, удалённых: {len(removed)})")
    print(f"Подсказки: {note}")
    print("Дальше:")
    print(f"  1) gh release upload {rel_tag} {upload_files} --clobber")
    print(f"  2) curl -o client-manifest.json https://raw.githubusercontent.com/{REPO}/main/client-manifest.json")
    print(f'  3) python make_update.py merge --full client-manifest.json --update "{mpath}" --tag {rel_tag} --push')
    if not tag:
        print("URL-ы частей не проставлены — при заливке укажи --tag client-<версия> (режим merge проставит сам).")


def gh_token() -> str:
    """Токен для --push: GH_TOKEN/GITHUB_TOKEN или `gh auth token`."""
    tok = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN")
    if tok and tok.strip():
        return tok.strip()
    try:
        import subprocess
        out = subprocess.run(["gh", "auth", "token"], capture_output=True, text=True, timeout=30)
        if out.returncode == 0 and out.stdout.strip():
            return out.stdout.strip()
    except Exception:
        pass
    return ""


def gh_headers() -> dict:
    """Заголовки для Contents API (токен из gh_token; без него — аноним:
    публичный репозиторий читается, запись потребует токен и падёт с
    понятной ошибкой в вызывающей функции)."""
    hdr = {
        "Accept": "application/vnd.github+json",
        "X-GitHub-Api-Version": "2022-11-28",
        "User-Agent": "make_update.py",
    }
    tok = gh_token()
    if tok:
        hdr["Authorization"] = f"Bearer {tok}"
    return hdr


def repo_file_get(path: str):
    """(sha, содержимое-байты) файла в корне репозитория, branch main."""
    import base64
    import urllib.request

    api = f"https://api.github.com/repos/{REPO}/contents/{path}"
    try:
        with urllib.request.urlopen(
                urllib.request.Request(f"{api}?ref=main", headers=gh_headers()), timeout=30) as r:
            data = json.load(r)
    except Exception as e:
        sys.exit(f"Не удалось получить {path} из репозитория: {e}")
    sha = data.get("sha")
    try:
        content = base64.b64decode(data.get("content") or "")
    except Exception as e:
        sys.exit(f"Не удалось разобрать содержимое {path}: {e}")
    return sha, content


def repo_file_put(path: str, sha, content: bytes, commit_msg: str) -> str:
    """Закоммитить файл в корень репозитория (Contents API). Возвращает SHA коммита."""
    import base64
    import urllib.error
    import urllib.request

    api = f"https://api.github.com/repos/{REPO}/contents/{path}"
    hdr = gh_headers()
    body = {
        "message": commit_msg,
        "content": base64.b64encode(content).decode("ascii"),
        "branch": "main",
    }
    if sha:
        body["sha"] = sha
    req = urllib.request.Request(api, data=json.dumps(body).encode("utf-8"), headers=hdr, method="PUT")
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            res = json.load(r)
    except urllib.error.HTTPError as e:
        detail = e.read().decode("utf-8", "replace")[:400]
        sys.exit(f"GitHub отклонил запись {path} ({e.code}): {detail}")
    except Exception as e:
        sys.exit(f"Не удалось записать {path}: {e}")
    return (res.get("commit") or {}).get("sha", "")


def push_manifest(path: str, commit_msg: str):
    """Закоммитить client-manifest.json в корень репозитория (Contents API)."""
    tok = gh_token()
    if not tok:
        sys.exit("Не нашёл токен для --push: выполни `gh auth login` или задай переменную GH_TOKEN.")
    # текущий sha файла (обязателен при обновлении существующего)
    sha, _ = repo_file_get("client-manifest.json")
    with open(path, "rb") as f:
        content = f.read()
    commit_sha = repo_file_put("client-manifest.json", sha, content, commit_msg)[:10]
    print(f"client-manifest.json закоммичен в репозиторий (main, {commit_sha}).")
    print("Через 1–2 минуты лаунчеры игроков увидят секцию update (CDN raw-ссылки кэширует до ~5 минут).")


def push_servers_json(version: str, patch_from: str):
    """Поднять clientVersion в servers.json до version и закоммитить.

    Уведомление об обновлении лаунчер показывает ТОЛЬКО когда clientVersion из
    servers.json отличается от метки в client_version.txt игрока. Забытый
    servers.json — самая частая причина «патч не пришёл»: манифест с секцией
    update лежит в репо, а игрокам ничего не предлагается, потому что версии
    совпадают. Поэтому merge --push делает этот шаг сам.
    """
    tok = gh_token()
    if not tok:
        sys.exit("Не нашёл токен для обновления servers.json: выполни `gh auth login` или задай переменную GH_TOKEN.")
    sha, raw = repo_file_get("servers.json")
    try:
        cfg = json.loads(raw.decode("utf-8"))
    except Exception as e:
        sys.exit(f"servers.json в репозитории не читается как JSON: {e}")
    old = str(cfg.get("clientVersion") or "")
    if old == version:
        print(f"servers.json: clientVersion уже {version} — менять не нужно.")
        return
    cfg["clientVersion"] = version
    content = (json.dumps(cfg, ensure_ascii=False, indent=2) + "\\n").encode("utf-8")
    commit_msg = f"servers.json: clientVersion {old or '—'} -> {version} (патч {patch_from} -> {version})"
    commit_sha = repo_file_put("servers.json", sha, content, commit_msg)[:10]
    print(f"servers.json закоммичен: clientVersion {old or '—'} -> {version} (main, {commit_sha}).")


def merge_manifests(full_path, update_path, tag, out_path, push=False):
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
    if tag and tag != f"client-{m.get('version')}":
        print(f"  ретро-патч: части патча обязаны лежать в релизе {tag} "
              f"(gh release upload {tag} ... --clobber), иначе у игроков будет 404.")
    if push:
        push_manifest(out_path, f"client-manifest: патч {upd.get('from')} -> {m.get('version')}")
        # манифест без поднятой метки в servers.json — «тихий» патч: секция
        # update лежит в репо, но лаунчер уведомление не показывает (версии
        # совпадают). Поднимаем clientVersion тем же запуском.
        push_servers_json(m.get("version"), upd.get("from"))
        print("Патч опубликован полностью: манифест + servers.json.")
    else:
        print("Закинь этот файл в корень репозитория (или попроси ассистента),")
        print(f"И ОБЯЗАТЕЛЬНО подними в servers.json clientVersion до \\"{m.get('version')}\\":")
        print("пока там старая метка, лаунчер молчит — уведомление об обновлении не придёт никому.")


def main():
    ap = argparse.ArgumentParser(description="Инкрементальные обновления клиента Rust 263")
    sub = ap.add_subparsers(dest="cmd", required=True)

    p1 = sub.add_parser("diff", help="собрать патч-пакет по двум папкам клиента")
    p1.add_argument("--old-dir", required=True, help="папка ТЕКУЩЕЙ опубликованной сборки (точная копия релиза)")
    p1.add_argument("--new-dir", required=True, help="папка НОВОЙ сборки")
    p1.add_argument("--version", required=True, help="новая версия, напр. 263.1")
    p1.add_argument("--from-version", default=None,
                    help="версия, с которой обновляем (по умолчанию — метка в old-dir/client_version.txt, иначе 263)")
    p1.add_argument("--out-dir", default="out_update", help="куда складывать (по умолчанию out_update)")
    p1.add_argument("--part-size", type=int, default=DEFAULT_PART_MB, help="размер части в МБ (по умолчанию 1900)")
    p1.add_argument("--tag", default=None, help="тег релиза (напр. client-263) — сразу проставить URL-ы")
    p1.add_argument("--exclude", action="append", default=[], help="доп. маска исключения (можно несколько раз)")
    p1.add_argument("--no-inject-cfg", action="store_true",
                    help="не вшивать cfg/client.cfg (оптимизацию) в новую папку")

    p3 = sub.add_parser("apply-cfg",
                        help="вшить cfg/client.cfg (оптимизацию) в папку клиента "
                             "перед сборкой новой полной сборки")
    p3.add_argument("--client-dir", required=True, help="папка клиента (с RustClient.exe)")

    p2 = sub.add_parser("merge", help="влить секцию update в манифест полной сборки")
    p2.add_argument("--full", required=True,
                    help="манифест полной сборки: для ретро-патча в существующий релиз — "
                         "актуальный client-manifest.json из корня репо, для нового релиза — "
                         "manifest.json из release_client-*")
    p2.add_argument("--update", required=True, help="update-manifest.json из режима diff")
    p2.add_argument("--tag", default=None, help="тег релиза для проставления URL-ов")
    p2.add_argument("--out", default="client-manifest.json", help="куда писать (по умолчанию client-manifest.json)")
    p2.add_argument("--push", action="store_true",
                    help="сразу закоммитить client-manifest.json в корень репозитория и поднять "
                         "clientVersion в servers.json (нужен `gh auth login` или переменная GH_TOKEN)")

    args = ap.parse_args()
    if args.cmd == "diff":
        if args.part_size < 1:
            sys.exit("--part-size должен быть не меньше 1 МБ")
        if not args.tag:
            print("URL-ы частей не проставлены — при заливке укажи --tag client-<версия> "
                  "(или они проставятся сами в режиме merge).")
        from_version = args.from_version or read_version_marker(args.old_dir) or "263"
        build_patch(args.old_dir, args.new_dir, args.version, from_version,
                    args.out_dir, args.part_size, args.tag, args.exclude,
                    inject_cfg=not args.no_inject_cfg)
    elif args.cmd == "apply-cfg":
        d = args.client_dir
        if not os.path.isdir(d):
            sys.exit(f"Папка не найдена: {d}\\n\\n" + hint_client_dirs(
                os.path.dirname(os.path.abspath(d)) or "."))
        if not os.path.isfile(os.path.join(d, "RustClient.exe")):
            sys.exit(f"В папке нет RustClient.exe: {d}\\n\\n" + hint_client_dirs(d))
        what = inject_optimized_cfg(d)
        cfg_path = os.path.join(d, "cfg", "client.cfg")
        with open(cfg_path, "r", encoding="utf-8") as f:
            n = sum(1 for line in f if line.strip())
        if what == "exists":
            print("cfg/client.cfg уже актуален — менять не нужно.")
        elif what == "backup":
            print(f"Готово: {cfg_path} ({n} convars) — прежний файл сохранён как client.cfg.bak.")
        else:
            print(f"Готово: {cfg_path} ({n} convars).")
        print("Дальше:")
        print("  — для ПАТЧА больше ничего не нужно: make_update.py diff вшьёт cfg сам;")
        print("  — для ПОЛНОЙ сборки: пакуй rar уже из этой папки (оптимизация внутри),")
        print("    затем pack_client.py pack и релиз client-* (см. docs/DEPLOY.md, п.1).")
    else:
        merge_manifests(args.full, args.update, args.tag, args.out, args.push)


if __name__ == "__main__":
    main()
