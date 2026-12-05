#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
gen_client_cfg.py — генерация cfg/client.cfg, вшиваемого в САМ КЛИЕНТ
(tools/client-optimization/client.cfg).

С 06.12.2026 настройки графики живут ТОЛЬКО В КЛИЕНТЕ: лаунчер их не пишет
и не перезаписывает (gfx.go и диалог настроек графики удалены). Единственный
источник оптимизации — файл cfg/client.cfg: новая сборка получает его через
apply-cfg/diff (tools/make_update.py), а игрок дальше меняет значения в
НАСТРОЙКАХ САМОЙ ИГРЫ (родные ползунки Rust) или консоли F1 — игра сохраняет
их в тот же файл.

Источник значений — рабочий конфиг игрока из СОВРЕМЕННОГО Rust. Полная
архивная копия лежит рядом: tools/client-optimization/newrust-client.cfg.
Перенесены графика, тени, эффекты, отсечение (culling), FPS/GC и родные
QoL-переключатели. НЕ переносятся личные/служебные значения: чувствительность
и бинды, геймпад, скины, жесты, громкости звука, debug-оверлеи
(global.perf, fps.build_info, netgraph), разрешение/режим экрана,
accessibility-цвета, флаги туториала, MIDI/RGB/покраска.

Таблица CFG ниже — источник истины: (convar, значение, комментарий).
Комментарии живут ТОЛЬКО здесь: в самом client.cfg комментариев быть не
должно — консоль игры исполняет каждую строку файла как команду, служебные
строки давали бы шум «unknown command» в F1-консоли.

Алиасы: клиент молча игнорирует неизвестные его сборке имена convars, поэтому
новое и старое имя одного параметра пишутся с одним значением (обе строки):
  grass.displacement <-> grass.disp_trample
  grass.distance     <-> grass.disp_distance
  effects.maxgibs    <-> graphics.maxgibs
  effects.antialiasing <-> effects.aa
  graphicssettings.anisotropicfiltering <-> graphics.af
  graphicssettings.shadowqualitypreset <-> graphics.shadowquality
Пара строк, помеченных «из прежнего пресета», — значения из старого
client.cfg (пресет «Средняя»), которых в конфиге нового Rust уже нет: они
оставлены, чтобы не потерять прежнюю оптимизацию.

Режимы:
  python3 tools/gen_client_cfg.py            — записать client.cfg из таблицы
  python3 tools/gen_client_cfg.py --check    — сверить файл с таблицей
                                               (код возврата 1 = разошёлся)

Когда запускать: ПОСЛЕ любого изменения таблицы CFG — cfg вшивается в клиента.
make_update.py при сборке патча берёт именно этот файл.

Только стандартная библиотека Python 3.8+.
"""

import argparse
import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OUT_CFG = os.path.join(ROOT, "tools", "client-optimization", "client.cfg")

# (convar, значение, комментарий) — комментарии НЕ попадают в client.cfg.
CFG = [
    # ---------- графика: мир и рендер (graphics.*)
    ("graphics.drawdistance", "1600", "дальность прорисовки (в новом cfg; меньше — выше FPS)"),
    ("graphics.lodbias", "0.9", "детализация LOD (чуть агрессивнее дефолта)"),
    ("graphics.fov", "90", "поле зрения"),
    ("graphics.vsync", "0", "вертикальная синхронизация выключена"),
    ("graphics.renderscale", "1", "масштаб рендера (слабым ПК — 0.75: мыльно, но быстро)"),
    ("graphics.renderscalesampling", "4", "метод даунскейла при renderscale < 1"),
    ("graphics.maxqueuedframes", "2", "кадры в очереди рендера"),
    ("graphics.viewmodeldepth", "true", "оружие не рисуется сквозь стены"),
    ("graphics.vm_fov_scale", "false", "модель оружия не масштабируется от FOV"),
    ("graphics.hlod", "true", "объединённые дальние меши"),
    ("graphics.collapserenderers", "true", "склейка рендереров — меньше draw calls"),
    ("graphics.parallax", "1", "параллакс-текстуры"),
    ("graphics.reflexmode", "1", "NVIDIA Reflex (снижает задержку ввода)"),
    ("graphics.reflexintervalus", "0", "интервал Reflex, мкс"),
    ("graphics.dlss", "2", "DLSS (без карты NVIDIA игнорируется)"),
    ("graphics.dlaa", "false", "DLAA выключен"),
    ("graphics.occlusionculling", "true", "отсечение невидимой геометрии — выше FPS"),
    ("graphics.clouds", "false", "плоские облака выключены (из прежнего пресета; объёмные — volumetric_clouds)"),
    ("graphics.volumetric_clouds", "2", "объёмные облака (слабым ПК — 0)"),
    ("graphics.contactshadows", "false", "контактные тени"),
    ("graphics.dof", "false", "размытие в глубину (DOF) выключено"),

    # ---------- новое меню настроек (graphicssettings.*)
    ("graphicssettings.anisotropicfiltering", "1", "анизотропная фильтрация (новое имя)"),
    ("graphics.af", "8", "анизотропная фильтрация (старое имя)"),
    ("graphicssettings.globaltexturemipmaplimit", "0", "качество текстур: 0 — высокое"),
    ("graphicssettings.enablelodcrossfade", "true", "плавные переходы LOD"),
    ("graphicssettings.softparticles", "true", "мягкие частицы"),
    ("graphicssettings.particleraycastbudget", "512", "бюджет лучей частиц (512 быстрее прежних 1024)"),
    ("graphicssettings.pixellightcount", "5", "пиксельные источники света"),
    ("graphicssettings.billboardsfacecameraposition", "false", "биллборды повернуты к камере"),

    # ---------- тени (из нового cfg; слабым ПК — shadowmode 0, shadowlights 0)
    ("graphics.shadowmode", "3", "режим теней"),
    ("graphics.shadowquality", "1", "качество теней (старое имя, низкое; из прежнего пресета)"),
    ("graphicssettings.shadowqualitypreset", "1", "пресет качества теней (новое меню, низкий)"),
    ("graphics.shadowlights", "3", "источники света с тенями"),
    ("graphics.shadowdistance", "250", "дистанция теней (из прежнего пресета, в новом cfg нет)"),
    ("graphics.shadowcascades", "1", "каскады теней (из прежнего пресета)"),
    ("graphics.grassshadows", "false", "тени травы (из прежнего пресета)"),
    ("graphics.aggressiveshadowlod", "true", "агрессивные LOD теней"),
    ("graphics.aggressiveshadowlodwearable", "true", "агрессивные LOD теней одежды"),
    ("graphics.impostorshadows", "false", "тени дальней растительности-импостеров"),
    ("shadowcaching.enabled", "false", "кэш теней выключен"),
    ("shadowcaching.enabledistancebasedframerates", "true", "частота кэша теней зависит от FPS"),
    ("shadowcaching.enableframeratelimiting", "true", "ограничение частоты обновления кэша теней"),
    ("shadowcaching.maxframeratedistance", "0.1", "кэш теней: близкая зона"),
    ("shadowcaching.minframeratedistance", "10", "кэш теней: дальняя зона"),
    ("shadowcaching.updatemaxframerate", "60", "кэш теней: макс. частота обновления"),
    ("shadowcaching.updateminframerate", "15", "кэш теней: мин. частота обновления"),

    # ---------- эффекты
    ("effects.antialiasing", "0", "сглаживание выключено (быстрее всего)"),
    ("effects.aa", "0", "сглаживание (старое имя)"),
    ("effects.ao", "false", "затенение (AO) выключено"),
    ("effects.bloom", "false", "свечение выключено (из прежнего пресета, в новом cfg нет)"),
    ("effects.shafts", "false", "солнечные лучи выключены"),
    ("effects.lensdirt", "false", "грязь на объективе выключена"),
    ("effects.motionblur", "false", "размытие в движении выключено"),
    ("effects.vignet", "false", "виньетка выключена"),
    ("effects.hurtoverlay", "false", "красный оверлей при уроне выключен"),
    ("effects.hurtoverleyapplylighting", "false", "освещение оверлея урона выключено"),
    ("effects.sharpen", "true", "резкость (компенсирует выключенное сглаживание)"),
    ("effects.creationeffects", "true", "эффекты создания предметов"),
    ("effects.otherplayerslightflares", "true", "вспышки фонарей других игроков"),
    ("effects.showoutlines", "true", "контуры построек"),
    ("effects.maxgibs", "0", "обломки выключены"),
    ("graphics.maxgibs", "0", "обломки (новое имя)"),
    ("effects.maxgibdist", "150", "дистанция прорисовки обломков"),
    ("effects.maxgiblife", "0", "время жизни обломков"),
    ("effects.mingiblife", "0", "минимальное время жизни обломков"),

    # ---------- рельеф, трава, объекты
    ("terrain.quality", "70", "качество рельефа"),
    ("terrain.geometryclipmaps", "true", "геометрия рельефа (clipmaps)"),
    ("grass.quality", "70", "плотность травы"),
    ("grass.displacement", "true", "деформация травы (новое имя)"),
    ("grass.disp_trample", "true", "деформация травы (старое имя)"),
    ("grass.distance", "100", "дальность травы (новое имя; слабым ПК — 0..50)"),
    ("grass.disp_distance", "100", "дальность травы (старое имя)"),
    ("grass.refresh_budget", "0.3", "бюджет обновления травы за кадр"),
    ("mesh.quality", "140", "качество объектов"),
    ("mesh.reducebonecountonlowlod", "true", "меньше костей на дальних LOD"),
    ("tree.quality", "140", "качество деревьев"),
    ("tree.meshes", "70", "меши деревьев"),
    ("decor.quality", "70", "качество декора"),
    ("particle.quality", "70", "качество частиц"),
    ("lod.grid_refresh_budget", "0.1", "бюджет обновления LOD-сетки за кадр"),

    # ---------- вода, отражения, SSS
    ("water.quality", "2", "качество воды"),
    ("water.reflections", "2", "отражения в воде (слабым ПК — 0..1)"),
    ("reflection.planarreflections", "true", "планарные отражения (false — быстрее)"),
    ("reflection.planarcount", "2", "число планарных отражений"),
    ("reflection.planarresolution", "1024", "разрешение планарных отражений"),
    ("sss.enabled", "true", "подповерхностное рассеивание (кожа; слабым ПК — false)"),
    ("sss.halfres", "true", "SSS в половинном разрешении"),
    ("sss.quality", "0", "качество SSS"),
    ("sss.scale", "1", "масштаб SSS"),

    # ---------- отсечение и инстансинг (меньше лишней геометрии — выше FPS)
    ("culling.entitymaxdist", "5000", "предельная дистанция прорисовки сущностей"),
    ("culling.entityminculldist", "15", "минимальная дистанция отсечения сущностей"),
    ("culling.entityminshadowculldist", "5", "минимальная дистанция отсечения теней сущностей"),
    ("culling.entityupdaterate", "5", "частота обновления отсечения сущностей"),
    ("culling.env", "true", "отсечение окружения"),
    ("culling.envmindist", "10", "минимальная дистанция отсечения окружения"),
    ("culling.safemode", "false", "безопасный (дорогой) режим отсечения выключен"),
    ("playercull.enabled", "true", "отсечение дальних игроков"),
    ("playercull.maxplayerdist", "5000", "предельная дистанция прорисовки игроков"),
    ("playercull.maxsleeperdist", "30", "дальше 30 м спящие не прорисовываются"),
    ("playercull.minculldist", "20", "минимальная дистанция отсечения игроков"),
    ("playercull.updaterate", "5", "частота обновления отсечения игроков"),
    ("playercull.visquality", "2", "качество видимости игроков"),
    ("render.instanced_rendering", "0", "инстансинг рендера выключен (из нового cfg)"),
    ("render.instancing_render_distance", "700", "дистанция инстансинга"),
    ("indirect_instancing.enabled", "false", "непрямая инстансация выключена (из нового cfg)"),
    ("render.show_building_blocked", "true", "подсветка «стройка заблокирована»"),

    # ---------- производительность: FPS и сборщик мусора
    ("fps.limit", "75", "лимит FPS (каждый может поменять в игре: НАСТРОЙКИ → Графика)"),
    ("fps.limitinbackground", "true", "лимит FPS, когда окно в фоне"),
    ("fps.limitinmenu", "true", "лимит FPS в меню игры"),
    ("gc.buffer", "1325", "буфер сборщика мусора, МБ (больше — реже фризы, выше расход ОЗУ)"),

    # ---------- игрок
    ("player.recoilcomp", "true", "компенсация отдачи"),
    ("player.cold_breath", "false", "пар на морозе выключен"),
    ("player.footik", "false", "IK ног выключен (экономия CPU)"),
    ("player.footikdistance", "30", "дистанция IK ног"),
    ("player.footikrate", "0.1", "скорость IK ног"),
    ("legs.enablelegs", "true", "свои ноги от первого лица"),
    ("projectile.preventcameraclip", "true", "камера не проходит сквозь стены при полёте снаряда"),

    # ---------- интерфейс и QoL
    ("client.crosshair", "true", "прицел включён"),
    ("crosshair.color", "0", "цвет прицела"),
    ("crosshair.dotsize", "1.7", "размер точки прицела"),
    ("crosshair.dynamic_spacing", "false", "динамический разлёт прицела"),
    ("crosshair.dynamic_visibility", "true", "динамическая видимость прицела"),
    ("crosshair.length", "7", "длина линий прицела"),
    ("crosshair.outline", "false", "обводка прицела"),
    ("crosshair.outlinecolor", "0", "цвет обводки прицела"),
    ("crosshair.spacing", "1", "разлёт линий прицела"),
    ("crosshair.style", "0", "стиль прицела"),
    ("crosshair.width", "2", "толщина линий прицела"),
    ("client.hitcross", "true", "крестик попадания"),
    ("client.headbob", "false", "покачивание камеры выключено"),
    ("client.hurtpunch", "false", "тряска камеры при уроне выключена"),
    ("client.clampscreenshake", "true", "ограничение тряски экрана"),
    ("client.throwprediction", "true", "траектория броска"),
    ("client.throwprediction_handorigin", "true", "траектория броска от руки"),
    ("client.building_guide_mode", "1", "подсказки строительства"),
    ("client.hammerhealthinfodisplaying", "true", "прочность постройки при наведении молотком"),
    ("client.io_arrow_important_only", "true", "стрелы электричества: только важные"),
    ("client.io_arrow_mode", "1", "режим стрел электричества"),
    ("client.map_marker_autoname", "true", "автоимена маркеров карты"),
    ("client.showsleepingbagsonmap", "true", "спальные мешки на карте"),
    ("client.showtoolcupboardsonmap", "true", "шкафы инструментов на карте"),
    ("client.showvendingmachinesonmap", "true", "торговые автоматы на карте"),
    ("client.showmissionprovidersonmap", "true", "квестодатели на карте"),
    ("ui.showinventoryplayer", "true", "модель игрока в инвентаре"),
    ("ui.inventoryplayerquality", "1", "качество модели игрока в инвентаре"),
    ("ui.showusebind", "true", "подсказка клавиши использования"),
    ("ui.showbeltbarbinds", "false", "бинды на панели пояса"),
    ("ui.worldnotifications", "0", "уведомления в мире"),
    ("inventory.autocloselootoutofrange", "true", "закрывать окно лута при отходе"),
    ("inventory.loadoutinventorypreview", "true", "превью содержимого на курсоре"),
    ("global.showblood", "false", "кровь выключена"),
    ("global.hideinteracttextwhileads", "true", "скрывать текст взаимодействия при прицеливании"),
    ("global.showitemcountsonpickup", "true", "количество предметов при подъёме"),
    ("global.usesingleitempickupnotice", "true", "уведомление о подъёме предмета"),
    ("nametags.enabled", "true", "ники над игроками"),
    ("clan.showclantags", "true", "теги кланов"),
    ("gametip.showgametips", "false", "подсказки игры выключены"),
    ("gametip.server_event_tips", "true", "уведомления о событиях сервера"),
    ("strobelight.forceoff", "true", "стробоскопический эффект выключен"),
    ("audio.advancedocclusion", "false", "продвинутое поглощение звука выключено (экономия CPU)"),
]


def normalize(value):
    """Булевы значения — в нижний регистр, как пишет сама игра."""
    v = value.strip()
    if v.lower() in ("true", "false"):
        return v.lower()
    return v


def cfg_text():
    lines = []
    seen = set()
    for name, value, _ in CFG:
        n = name.strip().lower()
        if n in seen:
            sys.exit(f"Дубликат convar в таблице: {name}")
        seen.add(n)
        lines.append(n + " " + normalize(value))
    return "".join(l + "\n" for l in sorted(lines))


def parse_cfg(path):
    got = {}
    with open(path, "r", encoding="utf-8") as f:
        for lineno, line in enumerate(f, 1):
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            parts = line.split(None, 1)
            if len(parts) != 2:
                sys.exit(f"{path}:{lineno}: строка без значения: {line!r}")
            got[parts[0].lower()] = parts[1]
    return got


def main():
    ap = argparse.ArgumentParser(description="cfg клиента из таблицы нового Rust")
    ap.add_argument("--check", action="store_true",
                    help="не писать файл, только сверить с таблицей")
    args = ap.parse_args()

    want = {name.strip().lower(): normalize(value) for name, value, _ in CFG}
    if args.check:
        if not os.path.isfile(OUT_CFG):
            print(f"НЕТ ФАЙЛА: {OUT_CFG} — запусти gen_client_cfg.py без --check")
            sys.exit(1)
        got = parse_cfg(OUT_CFG)
        bad = 0
        for k in sorted(set(want) | set(got)):
            w, g = want.get(k), got.get(k)
            if w != g:
                print(f"  расходится: {k}: в cfg {g!r}, в таблице {w!r}")
                bad += 1
        if bad:
            print(f"client.cfg разошёлся с таблицей ({bad} строк) — перегенерируй: "
                  f"python3 tools/gen_client_cfg.py")
            sys.exit(1)
        print(f"OK: {OUT_CFG} совпадает с таблицей ({len(want)} convars)")
        return

    os.makedirs(os.path.dirname(OUT_CFG), exist_ok=True)
    with open(OUT_CFG, "w", encoding="utf-8", newline="\n") as f:
        f.write(cfg_text())
    print(f"Готово: {OUT_CFG} — convars: {len(want)}")


if __name__ == "__main__":
    main()
