"""Exercise the complete coursework workflow on a disposable Compose project."""
import argparse
import concurrent.futures
import statistics
import time
from datetime import datetime, timedelta, timezone

from support import Context, require_test_target


def check(ctx):
    for who in ("teacher_a", "student_a1", "student_b1"):
        login = ctx.http("POST", "/api/login", {
            "username": who, "password": ctx.env[who.upper() + "_PASSWORD"],
        })
        ctx.tokens[who] = login["token"]
    a, b = "student_a1", "student_b1"
    sample = {
        "title": "数学复习 " + ctx.tag,
        "question": "解方程：x + 3 = 7。写出检查过程。",
        "topic": "一元一次方程",
        "rubric": "满分10。正确求得 x=4 并检验给10分。x=2 给0分，先解释等式两边应做相同运算。",
        "max_score": 10,
        "due_at": (datetime.now(timezone.utc) + timedelta(hours=1)).isoformat(),
    }
    ctx.http("POST", "/api/assignments", sample, who=a, expected=403)
    ctx.http("GET", "/api/assignments", who="anonymous", expected=401)
    assignment = ctx.http("POST", "/api/assignments", sample, expected=201)["id"]
    endpoint = f"/api/assignments/{assignment}/submissions"
    body = {"answer": "x=2。我把7减去了5。"}
    ctx.http("POST", endpoint, body, who=b, expected=404)
    assert all(item["id"] != assignment for item in ctx.http("GET", "/api/assignments", who=b))
    assert "rubric" not in next(item for item in ctx.http("GET", "/api/assignments", who=a) if item["id"] == assignment)

    ctx.shell("stop worker")
    try:
        def submit(_):
            start = time.monotonic()
            task = ctx.http("POST", endpoint, body, who=a, expected=202)["task_id"]
            return task, (time.monotonic() - start) * 1000

        with concurrent.futures.ThreadPoolExecutor(max_workers=8) as pool:
            returned = list(pool.map(submit, range(20)))
        task_id = returned[0][0]
        assert {task for task, _ in returned} == {task_id}, returned
        print("20 submissions: one task; concurrent P95 %.1f ms" % statistics.quantiles([ms for _, ms in returned], n=20, method="inclusive")[-1], flush=True)
        status_path = f"/api/tasks/{task_id}"
        pending = ctx.http("GET", status_path, who=a)
        assert pending["status"] == "pending" and pending["score"] is None, pending
        ctx.http("GET", status_path, who=b, expected=404)
        sid = pending["id"]
        assert ctx.sql(f"SELECT COUNT(*) FROM submissions WHERE assignment_id={assignment};") == "1"
        assert ctx.sql(f"SELECT COUNT(*) FROM grade_tasks WHERE submission_id={sid};") == "1"
        assert ctx.sql(f"SELECT COUNT(*) FROM grade_tasks t LEFT JOIN submissions s ON s.id=t.submission_id WHERE s.id IS NULL;") == "0"
    finally:
        ctx.shell("start worker")

    states = ["pending"]
    deadline = time.monotonic() + 120
    while time.monotonic() < deadline:
        task = ctx.http("GET", status_path, who=a)
        if states[-1] != task["status"]:
            states.append(task["status"])
        if task["status"] in ("failed", "succeeded"):
            break
        time.sleep(.2)
    assert task["status"] == "succeeded", task
    assert isinstance(task["score"], int) and task["score_source"] == "model", task
    assert task["attempts"] >= 1
    print("Stop/start states:", " → ".join(states), flush=True)

    expiring = dict(sample,title="截止验收 " + ctx.tag,
                    due_at=(datetime.now(timezone.utc) + timedelta(seconds=2)).isoformat())
    expired = ctx.http("POST", "/api/assignments", expiring, expected=201)["id"]
    time.sleep(2.2)
    ctx.http("POST", f"/api/assignments/{expired}/submissions", body, who=a, expected=409)

    grade = f"/api/submissions/{sid}/grade"
    ctx.http("PUT", grade, {"score":0, "feedback":"先核对等式两边减去的量。"}, who=a, expected=403)
    ctx.http("PUT", grade, {"score":11, "feedback":"invalid"}, expected=400)
    ctx.http("PUT", grade, {"score":0, "feedback":"先核对等式两边减去的量。"})
    assert ctx.http("GET", status_path, who=a)["score_source"] == "teacher"
    review = f"/api/reviews/{sid}"
    ctx.http("POST", review + "/attempts", {"answer":"未确认"}, who=a, expected=404)
    date = datetime.now(timezone.utc).date().isoformat()
    ctx.http("PUT", review, {"review_date":date}, who=a, expected=204)
    ctx.http("PUT", review, {"review_date":date}, who=b, expected=404)
    ctx.http("POST", review + "/attempts", {"answer":"两边都减3，再把 x=4 代入。"}, who=a, expected=201)
    record = next(x for x in ctx.http("GET", "/api/reviews", who=a) if x["submission_id"] == sid)
    assert record["status"] == "reviewed" and len(record["attempts"]) == 1, record
    ctx.http("PUT", grade, {"score":10, "feedback":"教师复核通过"})
    record = next(x for x in ctx.http("GET", "/api/reviews", who=a) if x["submission_id"] == sid)
    assert record["status"] == "resolved" and len(record["attempts"]) == 1, record
    ctx.http("POST", review + "/attempts", {"answer":"已移出清单"}, who=a, expected=404)
    assert any(entry["action"] == "authorization_denied" for entry in ctx.http("GET", "/api/audit"))
    print("PASS: isolation, model grading, teacher override and review history", flush=True)

    skill = next(s for s in ctx.http("GET","/api/skills") if s["name"] == "作业批改")
    original = skill["source_text"]
    skill_path = f"/api/skills/{skill['id']}"
    retry_sample = ctx.http("POST","/api/assignments",dict(sample,title="批改重试验收 " + ctx.tag),expected=201)
    ctx.http("PUT",skill_path,{"source_text":original.replace("启用：是","启用：否")})
    try:
        rejected = ctx.http("POST",f"/api/assignments/{retry_sample['id']}/submissions",body,who=a,expected=202)["task_id"]
        rejected_path = f"/api/tasks/{rejected}"
        result = wait_for_terminal(ctx,rejected_path,a)
        assert result["status"] == "failed" and result["score"] is None and result["answer"] == body["answer"],result
    finally:
        ctx.http("PUT",skill_path,{"source_text":original})
    ctx.http("POST",rejected_path+"/retry",who=a,expected=202)
    result = wait_for_terminal(ctx,rejected_path,a)
    assert result["status"] == "succeeded" and result["score_source"] == "model",result
    print("PASS: deadline, disabled grading, retained submission and manual retry",flush=True)


def wait_for_terminal(ctx,path,who):
    deadline=time.monotonic()+120
    while time.monotonic()<deadline:
        result=ctx.http("GET",path,who=who)
        if result["status"] in {"failed","succeeded"}:
            return result
        time.sleep(.25)
    raise AssertionError("task did not reach a terminal state")



if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-url", default="http://127.0.0.1:18083")
    parser.add_argument("--project", default="campusclaw_implementation")
    args = parser.parse_args()
    require_test_target(args.base_url, args.project)
    check(Context(args.base_url, args.project))
