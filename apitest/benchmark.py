"""Measure isolated HTTP submit acceptance, task status, and retrieval."""
import argparse
import concurrent.futures
import statistics
import time
from datetime import datetime, timedelta, timezone
from urllib.parse import urlencode

from retrieval_eval import login
from support import Context, require_test_target


def measure(label, count, clients, request):
    def sample(i):
        start = time.monotonic()
        try:
            result = request(i)
            return 1000 * (time.monotonic() - start), result, False
        except Exception:
            return 1000 * (time.monotonic() - start), None, True

    start = time.monotonic()
    with concurrent.futures.ThreadPoolExecutor(max_workers=clients) as pool:
        samples = list(pool.map(sample, range(count)))
    throughput = count / (time.monotonic() - start)
    p95 = statistics.quantiles([x[0] for x in samples], n=20, method="inclusive")[-1]
    errors = sum(x[2] for x in samples)
    print(f"{label}  clients={clients} requests={count}  {throughput:.1f} req/s  P95={p95:.1f} ms  errors={errors/count:.1%}")
    if errors:
        raise RuntimeError(f"{label}: {errors} requests failed")
    return [x[1] for x in samples]


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("--base-url", default="http://127.0.0.1:18083")
    p.add_argument("--project", default="campusclaw_implementation")
    p.add_argument("--count", type=int, default=30)
    p.add_argument("--clients", type=int, nargs="+", default=[1, 8, 16])
    p.add_argument("--retrieval", choices=["keyword","hybrid"], default="keyword")
    args = p.parse_args()
    require_test_target(args.base_url, args.project)
    ctx = Context(args.base_url,args.project)
    login(ctx,"teacher_a")
    login(ctx,"student_a1")
    query = "/api/search?" + urlencode({"q":"等式两边","retrieval":args.retrieval})
    assignments = []
    for clients in args.clients:
        assignments.clear()
        for i in range(args.count):
            item = ctx.http("POST","/api/assignments",{
                "title":f"接口压测 {ctx.tag}/{clients}/{i}", "question":"解方程 x+3=7。",
                "rubric":"x=4 得满分。", "topic":"一元一次方程", "max_score":10,
                "due_at":(datetime.now(timezone.utc)+timedelta(hours=1)).isoformat(),
            },expected=201)
            assignments.append(item["id"])
        ctx.shell("stop worker")
        try:
            tasks = measure("submit",args.count,clients,lambda i:ctx.http(
                "POST",f"/api/assignments/{assignments[i]}/submissions",{"answer":"x=4"},
                who="student_a1",expected=202)["task_id"])
            measure("status",args.count,clients,lambda i:ctx.http("GET",f"/api/tasks/{tasks[i]}",who="student_a1"))
            measure("search",args.count,clients,lambda i:ctx.http("GET",query,who="student_a1"))
        finally:
            ctx.shell("start worker")
