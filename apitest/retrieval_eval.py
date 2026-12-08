"""Compare keyword and hybrid retrieval against fixed, synthetic material and questions."""
import argparse
import json
import statistics
import time
from pathlib import Path
from urllib.parse import urlencode

from support import Context, require_test_target

MATERIALS = {
    "一元一次方程": "解一元一次方程时，等式两边同时加上或减去同一个数，等式依然成立。移项时需要改变符号。检验可把未知数代入原等式。",
    "分数通分": "异分母分数相加之前先找分母的最小公倍数，将两个分数化成分母一致的分数。扩大分母时，分子同步扩大相同倍数。",
    "三角形面积": "三角形面积等于底乘对应高再除以二。高与底垂直，计算前统一长度单位。",
    "行程问题": "匀速运动中路程等于速度乘时间。计算行程题前，检查速度和时间的单位是否一致。",
    "负数去括号": "负系数乘到括号内的每一项，括号中的正负号需根据乘法符号规则重新判定。",
    "求平均数": "算术平均数等于所有数值相加后的总和除以数值个数。平均数通常用来描述一组数据的中心水平。",
    "二班圆周率": "圆周率是圆的周长与直径之比，通常用 π 表示。",
    "二班勾股定理": "直角三角形的两个直角边的平方和等于斜边的平方。",
}

SAMPLES = [
    ("等式两边", "一元一次方程"), ("怎样验证未知量求得对不对", "一元一次方程"),
    ("最小公倍数", "分数通分"), ("分母不同的两个分数如何相加", "分数通分"),
    ("底乘对应高", "三角形面积"), ("求一块三角形地的面积公式", "三角形面积"),
    ("路程等于速度乘时间", "行程问题"), ("每小时走五公里走了三小时怎么求距离", "行程问题"),
    ("负系数", "负数去括号"), ("负号乘进括号时内部各项怎么办", "负数去括号"),
    ("算术平均数", "求平均数"), ("如何用数据总数和值之和计算均值", "求平均数"),
    ("月球的平均半径是多少", None), ("光合作用吸收哪些气体", None),
    ("宋朝皇帝是谁", None), ("北极熊吃什么", None),
    ("圆周率", None), ("周长与直径之比", None), ("勾股定理", None), ("直角边的平方和", None),
]


def login(ctx, whom):
    ctx.tokens[whom] = ctx.http("POST", "/api/login", {
        "username": whom, "password": ctx.env[whom.upper() + "_PASSWORD"],
    })["token"]


def seed(ctx):
    for teacher, names in [("teacher_a", list(MATERIALS)[:6]), ("teacher_b", list(MATERIALS)[6:])]:
        login(ctx, teacher)
        existing = {x["filename"] for x in ctx.http("GET", "/api/materials", who=teacher)}
        for title in names:
            name = title + ".txt"
            if name not in existing:
                ctx.http("POST", "/api/materials", who=teacher, expected=201, form=(name, MATERIALS[title]))


def run(ctx, mode):
    output = []
    for i, (query, expected) in enumerate(SAMPLES):
        start = time.monotonic()
        data = ctx.http("GET", "/api/search?" + urlencode({"q":query, "retrieval":mode}), who="student_a1")
        elapsed = round((time.monotonic()-start)*1000,2)
        hits = data["hits"]
        assert data["retrieval"] == mode, data["retrieval"]
        assert all(not h["title"].startswith("二班") for h in hits), query
        for hit in hits:
            source = ctx.http("GET",hit["material_url"],who="student_a1")["content"]
            assert source[hit["char_start"]:hit["char_end"]].strip().startswith(hit["excerpt"].removesuffix("…")),hit
        output.append({
            "case":i+1, "query":query, "expected_title":expected, "titles":[h["title"] for h in hits[:3]],
            "matches": (expected in [h["title"] for h in hits[:3]]) if expected else not hits,
            "ms":elapsed,
        })
    return output


if __name__=="__main__":
    p=argparse.ArgumentParser()
    p.add_argument("--base-url",default="http://127.0.0.1:18085")
    p.add_argument("--project",default="campusclaw_model_test")
    p.add_argument("--output",type=Path)
    args=p.parse_args()
    require_test_target(args.base_url, args.project)
    ctx=Context(args.base_url,args.project)
    seed(ctx)
    login(ctx,"student_a1")
    expected_chunks = int(ctx.sql("SELECT COUNT(*) FROM knowledge_chunks;"))
    deadline = time.monotonic() + 90
    while time.monotonic() < deadline:
        collections = json.loads(ctx.shell("exec -T api wget -q -O - http://qdrant:6333/collections"))
        for collection in collections["result"]["collections"]:
            data = json.loads(ctx.shell("exec -T api wget -q -O - http://qdrant:6333/collections/" + collection["name"]))
            if data["result"]["points_count"] >= expected_chunks:
                break
        else:
            time.sleep(2)
            continue
        break
    else:
        raise RuntimeError("Qdrant did not finish indexing the evaluation corpus")
    results={mode:run(ctx,mode) for mode in ("keyword","hybrid")}
    for mode, rows in results.items():
        matches = sum(x["matches"] for x in rows)
        positive = sum(x["matches"] for x in rows if x["expected_title"])
        negatives = sum(x["matches"] for x in rows if not x["expected_title"])
        median = statistics.median(x["ms"] for x in rows)
        print(f"{mode}: {matches}/20; hit@3 {positive}/12; correct abstention {negatives}/8; median {median:.1f} ms")
    if args.output:
        args.output.write_text(json.dumps(results,ensure_ascii=False,indent=2)+"\n",encoding="utf-8")
