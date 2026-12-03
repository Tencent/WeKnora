#!/usr/bin/env python3
"""Generate review drafts from frozen iteration evidence; never publish automatically."""

import argparse
import hashlib
import json
import re
import subprocess
import sys
from pathlib import Path

ARTIFACTS = ("01-version-prd.md", "02-changes.md", "03-test-impact.md", "04-test-cases.md")
PROTOCOL = Path.home() / "GitHub/PromptKit/protocols/reasoning/requirements-from-implementation.md"


def dump(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def load(path):
    return json.loads(path.read_text(encoding="utf-8"))


def git(repo, *args):
    return subprocess.check_output(["git", "-C", str(repo), *args]).decode().strip()


def go_string(source, name):
    match = re.search(r'func\s+' + re.escape(name) + r'\s*\([^{;]*\{\s*return\s+(\w+)', source)
    if not match or match.group(1) not in ("true", "false"):
        raise ValueError(f"cannot prove boolean predicate {name}: expected one literal return")
    return match.group(1)


def config_rows(raw):
    rows = json.loads(raw)
    if not isinstance(rows, list) or any(not isinstance(r, dict) for r in rows):
        raise ValueError("config evidence must be an array of records")
    return rows


def requirement(req, title, rule, source):
    return {"id": req, "title": title, "rule": rule, "status": "observed", "scope": "contract",
            "confidence": "high", "source": source, "acceptance": []}


CAPABILITIES = {
    "shenbing": {
        "prefix": "SB", "title": "神兵升级", "table": "DictShenBingUpgrade",
        "entry": "wf_dhxx_game/service/shenbing/upgrade.go", "symbol": "ShenBing.Upgrade",
        "config": "服务器配置_正式版本/DictShenBingUpgrade.json", "copy": "assets/Dicts/DictShenBingUpgrade.json",
        "row_key": ("id",), "level_field": "levelLimit", "cost_field": "consume", "cost_pattern": r"2_(\d+)_(\d+)",
        "predicate_check": "IsMoreConditionMet(conf.Condition)", "spend": "UseItemFromBackpack",
        "deferred": "items = append(items, conf.Consume...)", "req_rule": "检查当前行而非目标行；多级升级逐级校验，任一级拒绝则整次不扣费、不推进等级",
        "planning_terms": ("当前等级", "condition", "空条件", "不扣费"),
    },
    "xuemai": {
        "prefix": "XM", "title": "血脉升星", "table": "DictXuemaiShengXing",
        "entry": "wf_dhxx_game/service/xuemai/star.go", "symbol": "XueMai.Star",
        "config": "服务器配置_正式版本/DictXuemaiShengXing.json", "copy": "assets/Dicts/DictXuemaiShengXing.json",
        "row_key": ("id", "level"), "level_field": "lvMax", "cost_field": "cost", "cost_pattern": r"2_(\d+)_(\d+)",
        "predicate_check": "IsMoreConditionMet(curStarCfg.Condition)", "spend": "UseItemFromBackpack",
        "deferred": None, "req_rule": "检查当前星级配置行；条件不满足返回 ConditionNotEnough，不扣材料、不改星级",
        "planning_terms": ("当前等级", "condition", "空条件", "不扣费"),
    },
}


def capability_of(manifest):
    name = manifest.get("capability", "shenbing")
    if name not in CAPABILITIES:
        raise ValueError(f"unregistered capability: {name}")
    return name, CAPABILITIES[name]


def generate(package):
    manifest, evidence = load(package / "input-manifest.json"), load(package / "change-package.json")
    cap_name, cap = capability_of(manifest)
    prefix = cap["prefix"]
    blobs = {(role, f["path"]): package / f["head"]["artifact"] for role, src in evidence["sources"].items()
             for f in src["files"] if f["head"]}
    base_blobs = {(role, f["path"]): package / f["base"]["artifact"] for role, src in evidence["sources"].items()
                  for f in src["files"] if f["base"]}
    read = lambda role, path: blobs[(role, path)].read_text(encoding="utf-8")
    protocol = PROTOCOL.read_text(encoding="utf-8")
    if "Preserve semantic fidelity" not in protocol or "Derive acceptance criteria" not in protocol:
        raise ValueError("PromptKit requirements protocol is not the expected version")
    old_entry = base_blobs.get(("backend", cap["entry"]), None)
    old_upgrade = old_entry.read_text(encoding="utf-8") if old_entry else ""
    old_conditions_path = "wf_dhxx_service/game/role_condition.go"
    old_conditions = base_blobs[("backend", old_conditions_path)].read_text(encoding="utf-8") if ("backend", old_conditions_path) in base_blobs else ""
    upgrade = read("backend", cap["entry"])
    conditions = read("backend", old_conditions_path)
    server_rows = config_rows(read("config", cap["config"]))
    client_rows = config_rows(read("frontend", cap["copy"]))
    key = lambda r: tuple(int(r[k]) for k in cap["row_key"])
    by_id = {key(r): r for r in server_rows}
    clients = {key(r): r for r in client_rows}
    if len(by_id) != len(server_rows) or len(clients) != len(client_rows):
        raise ValueError(f"{cap['table']}: row_key {cap['row_key']} is not unique")
    first_group = min(k[0] for k in by_id)
    first = min(k for k in by_id if k[0] == first_group)
    locked = next((k for k in sorted(by_id) if str(by_id[k].get("condition", "")).startswith("71_")), None)
    locked_client = next((k for k in sorted(clients) if str(clients[k].get("condition", "")).startswith("71_")), None)
    copy_checks = [c for c in evidence["alignment_checks"] if c["config_path"] == cap["config"]]
    if not copy_checks or copy_checks[0]["status"] not in ("same_bytes", "different_bytes"):
        raise ValueError("selected config/client copy comparison is unavailable")
    def group_of(k):
        """Rows of one progression: same leading key(s); the last component is the level."""
        return sorted(x for x in by_id if x[:-1] == k[:-1])
    def prev_row(k):
        group = group_of(k)
        i = group.index(k)
        return by_id[group[i - 1]] if i else None
    before = prev_row(locked) if locked else None
    if locked is not None and locked != first and not by_id[first].get("condition", "") is False and by_id[first].get("condition", ""):
        raise ValueError("expected empty-condition rows before the condition boundary")
    predicate = go_string(conditions, "checkTianMingTaiNode")
    prd_text = (package / evidence["prd_sources"][0]["head"]["artifact"]).read_text(encoding="utf-8")
    for phrase in cap["planning_terms"]:
        if phrase not in prd_text:
            raise ValueError(f"planning evidence does not establish expected rule: {phrase}")
    loop = re.search(r"for i := 1; i <= int\(req\.Level\); i\+\+ \{(.*?)\n\t\}", upgrade, re.S)
    body = loop.group(1) if loop else ""
    if cap["deferred"]:
        checks = (body.find(cap["level_field"]) < body.find(cap["predicate_check"])
                  and upgrade.find(cap["predicate_check"]) < upgrade.find(cap["spend"]))
        if not loop or not checks:
            raise ValueError("cannot prove upgrade checks condition before spending: review source manually")
        if cap["deferred"] not in body or cap["spend"] not in upgrade:
            raise ValueError("cannot prove deferred spending: review source manually")
    else:
        if upgrade.find(cap["predicate_check"]) < 0 or not 0 <= upgrade.find(cap["predicate_check"]) < upgrade.find(cap["spend"]):
            raise ValueError("cannot prove entry checks condition before spending: review source manually")
    if locked is None and locked_client is None:
        raise ValueError("neither config export nor client copy carries a 71_ condition row: nothing to test for this capability")
    client_locked_rows = sum(1 for k in clients if str(clients[k].get("condition", "")).startswith("71_"))
    label = lambda k: "/".join(f"{f}={v}" for f, v in zip(cap["row_key"], k))
    if locked is None:
        conflict = {"point": f"TP-{prefix}-004", "text": f"配置仓 {cap['table']} 无 71_ 条件行，客户端副本有 {client_locked_rows} 行（首行 {label(locked_client)}）；无法判定服务端加载值，不生成条件拒绝用例"}
    elif clients.get(locked, {}).get("condition") != by_id[locked].get("condition"):
        conflict = {"point": f"TP-{prefix}-004", "text": f"配置 {label(locked)} 为 {by_id[locked]['condition']}，客户端副本为 {clients.get(locked, {}).get('condition')}；不生成跨端通过预期"}
    else:
        conflict = None
    title = cap["title"]
    requirements = [
        requirement(f"REQ-{prefix}-001", f"{title}按当前行检查条件",
                    f"策划条款：{cap['req_rule']}；空条件放行，多条件全部满足。",
                    [f"{cap['entry']}#{cap['symbol']}", f"{old_conditions_path}#IsMoreConditionMet"]),
        requirement(f"REQ-{prefix}-002", f"{title}条件 71 的本版处理",
                    f"策划条款允许 71_节点ID；本版服务端谓词返回 {predicate}；条件不满足时才由入口返回 ConditionNotEnough。" + ("客户端按节点进度计算，跨端策略须裁定。" if predicate == "false" and "tianMingTaiLevel" in read("frontend", "assets/Script/Cache/Condition/CacheCondition.ts") else "未从冻结证据证明客户端计算，需人工复核。"),
                    ["doc/天命台条件限制.md#条件和范围", f"{old_conditions_path}#checkTianMingTaiNode"]),
    ]
    for item in requirements:
        item["source_hash"] = hashlib.sha256("".join(item["source"]).encode()).hexdigest()
    changes = [
        {"id": f"CHG-{prefix}-001", "kind": "Direct / Contract", "before": f"上版入口未调用 IsMoreConditionMet" if old_upgrade and cap["predicate_check"] not in old_upgrade else "无法从冻结基线判定上版入口检查", "after": "插入当前行条件检查；不满足返回 ConditionNotEnough", "req": [f"REQ-{prefix}-001", f"REQ-{prefix}-002"]},
        {"id": f"CHG-{prefix}-002", "kind": "Contract", "before": ("上版未注册 TianMingTai 条件" if old_conditions and "TianMingTai" not in old_conditions else "无法从冻结基线判定上版条件注册"), "after": f"服务端条件 71 返回 {predicate}；拒绝用例是否成立须以该谓词为准", "req": [f"REQ-{prefix}-002"]},
    ]
    if conflict:
        changes.append({"id": f"CHG-{prefix}-003", "kind": "Contract / 待确认", "before": "无法从所选证据判定历史配对",
                        "after": ("配置仓导出无 71_ 条件行" if locked is None else f"配置 {label(locked)} 为 {by_id[locked]['condition']}") + f"；客户端副本 " + (f"有 {client_locked_rows} 行 71_" if locked_client else "无 71_ 行"), "req": [f"REQ-{prefix}-002"]})
    server_rejects = predicate == "false"
    points = [
        {"id": f"TP-{prefix}-001", "scope": f"SCOPE-{prefix}-001", "group": "Must Run", "decision": "add" if locked is not None else "review", "rule": f"当前行条件 71 的服务端结果为 {predicate}；按该结果核对是否拒绝及扣费、进度是否不变", "req": [f"REQ-{prefix}-001", f"REQ-{prefix}-002"]},
        {"id": f"TP-{prefix}-002", "scope": f"SCOPE-{prefix}-001", "group": "Regression", "decision": "review", "rule": "当前行空条件且其他门槛满足，不阻断操作并核对扣费和进度", "req": [f"REQ-{prefix}-001"]},
    ]
    if locked is not None and cap["deferred"]:
        points.append({"id": f"TP-{prefix}-003", "scope": f"SCOPE-{prefix}-001", "group": "Must Run", "decision": "add", "rule": "多级涉及的末行条件 71 的服务端结果决定整次请求；拒绝时整次不扣费、不推进任何一级", "req": [f"REQ-{prefix}-001"]})
    if conflict:
        points.append({"id": f"TP-{prefix}-004", "scope": f"SCOPE-{prefix}-002", "group": "Review Only", "decision": "review", "rule": "核对配置发布配对与客户端阶段策略；未裁定不生成跨端通过预期", "req": [f"REQ-{prefix}-002"]})
    scopes = [{"id": f"SCOPE-{prefix}-001", "group": "Must Run / Regression", "changes": [f"CHG-{prefix}-001", f"CHG-{prefix}-002"]}]
    if conflict:
        scopes.append({"id": f"SCOPE-{prefix}-002", "group": "Review Only", "changes": [f"CHG-{prefix}-002", f"CHG-{prefix}-003"]})
    cases = []
    samples = []
    if locked is not None:
        samples.append((by_id[locked], 1, "locked"))
    if not by_id[first].get("condition", ""):
        samples.append((by_id[first], 1, "empty"))
    multi_start = prev_row(locked) if locked is not None else None
    if locked is not None and cap["deferred"] and multi_start is not None and not multi_start.get("condition", "") and len(group_of(locked)) >= 3:
        samples.append((multi_start, 2, "multi"))
    for i, (row, amount, kind) in enumerate(samples, 1):
        material = re.fullmatch(cap["cost_pattern"], row[cap["cost_field"]])
        if not material:
            raise ValueError(f"unsupported cost format in config row {row[cap['row_key']]}")
        item, cost = material.group(1), int(material.group(2))
        rejected = kind != "empty" and server_rejects
        row_k = key(row)
        last = by_id[(*row_k[:-1], row_k[-1] + amount - 1)]
        current_cost = int(re.fullmatch(cap["cost_pattern"], last[cap["cost_field"]]).group(2))
        level = max(by_id[(*row_k[:-1], row_k[-1] + j)][cap["level_field"]] for j in range(amount))
        stock = cost + 100
        unit = "级" if cap["deferred"] else "星"
        expected = (f"返回 ConditionNotEnough；{title} {label(row_k)} 不变，材料仍为 {stock} 个" if rejected
                    else f"操作成功，{title} {label(row_k)} → {label((*row_k[:-1], row_k[-1] + amount))}，材料剩 {stock - current_cost} 个")
        point = points[{"locked": 0, "empty": 1, "multi": 2}[kind]]
        cases.append({
            "id": f"TC-{prefix}-{i:03d}", "point": point["id"], "scope": f"SCOPE-{prefix}-001", "group": "Must Run" if kind != "empty" else "Regression",
            "status": "draft", "confidence": "high",
            "source": [f"config:{cap['table']}.json@{label(key(row))}", f"server:{cap['entry']}#{cap['symbol']}", f"server:{old_conditions_path}#IsMoreConditionMet"],
            "precondition": f"角色持有允许操作的目标，其他门槛和背包满足样本要求" + ("；指定配置仓导出作为样本；条件 71 的服务端结果以本版冻结证据为准" if kind != "empty" else "；扣费及进度写入正常"),
            "data": f"{title} {label(key(row))}、操作量 {amount}、门槛 {cap['level_field']}={level}、材料 {item} 有 {stock} 个；起始行 condition={row['condition'] or '空'}，{cap['cost_field']}={row[cap['cost_field']]}" + (f"；末行 condition={last['condition']}" if amount > 1 else ""),
            "expected": expected,
            "req": [point["req"][0]],
        })
    baseline_available = bool(manifest.get("reviewed_baseline"))
    baseline = manifest.get("reviewed_baseline") or {}
    baseline_conflict = []
    if baseline:
        if baseline.get("iteration_id") == manifest["iteration_id"]:
            raise ValueError("reviewed baseline cannot be the iteration being generated")
        if set(baseline.get("sources", {})) != set(manifest["sources"]) or any(not src.get("head") for src in baseline["sources"].values()):
            raise ValueError("reviewed baseline must pin all three source heads")
        if baseline.get("decision_status") != "reviewed" or baseline.get("case_status") != "reviewed":
            raise ValueError("reviewed baseline decisions and cases must be reviewed")
        if baseline.get("capability_source_hash") != evidence["sources"]["backend"]["files"][0]["head"]["sha256"]:
            baseline_conflict.append({"point": None, "text": "当前入口指纹与已审基线登记不一致；旧判定不可直接复用，全部测试点待复核"})
        for point in points:
            point["baseline_decision"] = "review"
            point["baseline_source"] = baseline["iteration_id"]
    pending = baseline_conflict + ([conflict] if conflict else [])
    return {"manifest": manifest, "capability": cap_name, "capability_prefix": prefix, "evidence": evidence, "requirements": requirements, "changes": changes,
            "scopes": scopes, "points": points, "cases": cases, "pending": pending, "baseline": {k: v for k, v in baseline.items() if k != "documents"}, "baseline_conflict": baseline_conflict,
            "mode": "baseline-available" if baseline_available else "explicit-input-degraded", "predicate": predicate,
            "degradation": None if baseline_available else "未读取已审基线；只按显式提交生成，无法判定相对已审版本的变更"}


def cell(value):
    return str(value).replace("|", "\\|").replace("\n", " ")


def render(model):
    mid, mode = model["manifest"]["iteration_id"], model["mode"]
    head = f"待审核草稿 · `{mid}` · 固定提交证据生成；源码观察不是游戏执行结果。\n\n"
    if mode == "explicit-input-degraded":
        head += "> 降级：未读取已审基线；仅使用显式输入，无法判定相对已审版本的变更。\n\n"
    roles = {path: role for role, src in model["evidence"]["sources"].items() for f in src["files"] for path in [f["path"]]}
    def link(source):
        path, symbol = source.split("#")
        if path == "doc/天命台条件限制.md":
            artifact = "evidence/prd/0/head.blob"
        else:
            artifact = f"evidence/{roles[path]}/{[f['path'] for f in model['evidence']['sources'][roles[path]]['files']].index(path)}/head.blob"
        return f"[{source}]({artifact})"
    prd = [head, "## 本版规则\n"]
    for r in model["requirements"]:
        prd += [f"### {r['id']}：{r['title']}\n", f"- Status: observed · Scope: {r['scope']} · Confidence: {r['confidence']}\n",
                f"- Rule: {r['rule']}\n- Source: " + "；".join(link(source) for source in r["source"]) + "\n"]
    prd += ["\n## 待确认\n"] + ([f"- {p['text']}。" for p in model["pending"]] or ["- 无。"])
    changes = [head, "## 本版变更\n", "相对清单内固定的三源 base 比较；未读取已审版本基线时，不把首次描述当作新增。\n", "| ID | 类型 | 上版 | 本版 | PRD |", "|---|---|---|---|---|"]
    changes += [f"| {c['id']} | {cell(c['kind'])} | {cell(c['before'])} | {cell(c['after'])} | {', '.join(c['req'])} |" for c in model["changes"]]
    impact = [head, "## 受影响的测试范围\n", "| 范围 | 分组 | 变更 |", "|---|---|---|"]
    impact += [f"| {s['id']} | {s['group']} | {', '.join(s['changes'])} |" for s in model["scopes"]]
    impact += ["\n## 测试点\n", "| 测试点 | 范围 / 分组 / 决策提案 | 判定规则 | PRD |", "|---|---|---|---|"]
    impact += [f"| {p['id']} | {p['scope']} / {p['group']} / {p['decision']} | {p['rule']} | {', '.join(p['req'])} |" for p in model["points"]]
    cases = [head]
    for c in model["cases"]:
        cases += [f"### {c['id']}\n", f"- 追踪：{', '.join(c['req'])} → {', '.join(ch['id'] for ch in model['changes'] if set(c['req']) & set(ch['req']))} → {c['scope']} → {c['point']}；{c['group']} / P1 / {c['status']} / {c['confidence']}\n",
                  f"- 前置条件：{c['precondition']}\n- 前置数据：{c['data']}\n- 预期结果：{c['expected']}\n- 来源：{'；'.join(c['source'])}\n"]
    cases += ["## 待确认\n"] + ([f"- {p['text']}。" for p in model["pending"]] or ["- 无。"])
    return {"01-version-prd.md": "\n".join(prd), "02-changes.md": "\n".join(changes), "03-test-impact.md": "\n".join(impact), "04-test-cases.md": "\n".join(cases)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("package", type=Path, help="frozen output of iteration_evidence.py")
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    try:
        if not PROTOCOL.is_file():
            raise ValueError(f"PromptKit protocol missing: {PROTOCOL}")
        model = generate(args.package)
        texts = render(model)
        staged = args.out / ".trace.json.tmp"
        staged.write_text(json.dumps(model, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        for name, text in texts.items():
            (args.out / f".{name}.tmp").write_text(text, encoding="utf-8")
        staged.replace(args.out / "trace.json")
        for name in texts:
            (args.out / f".{name}.tmp").replace(args.out / name)
        print(f"generated {len(texts)} drafts in {args.out}; mode={model['mode']}; draft only, not published")
    except (OSError, ValueError, KeyError, IndexError, TypeError) as exc:
        parser.exit(1, f"iteration pipeline: {exc}\n")


if __name__ == "__main__":
    main()
