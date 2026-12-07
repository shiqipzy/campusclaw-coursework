"""Verify both course tools over real DeepSeek and the internal MCP service."""
import argparse
from datetime import datetime, timedelta, timezone

from retrieval_eval import login
from support import Context, require_test_target


def check(c):
    login(c,"teacher_a")
    login(c,"student_a1")
    teacher,student="teacher_a","student_a1"
    server=next(x for x in c.http("GET","/api/mcp/servers") if x["name"]=="campus-tools")
    server=c.http("POST",f"/api/mcp/servers/{server['id']}/connect")
    assert {"knowledge_hint","my_mistake_summary"} <= {t["name"] for t in server["tools"]}

    sample=c.http("POST","/api/assignments",{
        "title":"MCP 学情验收 "+c.tag, "question":"先按等式规则检查 x+3=7。",
        "topic":"方程复习 "+c.tag, "rubric":"x=4 得满分。", "max_score":10,
        "due_at":(datetime.now(timezone.utc)+timedelta(hours=1)).isoformat(),
    },expected=201)
    task=c.http("POST",f"/api/assignments/{sample['id']}/submissions",{"answer":"x=2"},who=student,expected=202)
    submission=c.http("GET",f"/api/tasks/{task['task_id']}",who=student)
    c.http("PUT",f"/api/submissions/{submission['id']}/grade",{"score":0,"feedback":"核对等式两边的运算。"})
    c.http("PUT",f"/api/reviews/{submission['id']}",{
        "review_date":datetime.now(timezone.utc).date().isoformat(),
    },who=student,expected=204)

    for name,trigger,prompt,expected in [
        ("knowledge_hint","知识点提示","请调用知识点提示工具，查询方程的提示。","等式两边"),
        ("my_mistake_summary","本人错题摘要","请调用工具查看本人错题摘要，并总结需要复习的知识点。",sample["topic"]),
    ]:
        source=(f"名称：{trigger}{c.tag}\n适用条件：{trigger}\n"
                f"工具：{name}@campus-tools\n启用：是\n\n使用已绑定的工具回答。")
        skill=c.http("POST","/api/skills",{"source_text":source},expected=201)
        agent=c.http("POST","/api/agents",{
            "name":trigger+c.tag,"enabled":True,"prompt":"用户请求适用工具时先实际调用一次，再简短总结结果。",
            "skill_ids":[skill["id"]],"material_ids":[],
        },expected=201)
        conv=c.http("POST","/api/conversations",{"agent_id":agent["id"]},who=student,expected=201)
        result=c.chat(prompt,conv=conv["id"],who=student)
        calls=[call for event in result["events"] if event["event"]=="tool_calls" for call in event["data"]["tool_calls"]]
        assert any(call["status"]=="ok" and call["ref"]==name+"@campus-tools" and expected in call["text"] for call in calls),calls
        assert any(entry["tool_ref"]==name+"@campus-tools" and entry["status"]=="ok" for entry in c.http("GET","/api/mcp/calls",who=teacher))
        print(f"PASS: {name} discovered, bound, called in a real DeepSeek stream and audited",flush=True)


if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--base-url",default="http://127.0.0.1:18085")
    parser.add_argument("--project",default="campusclaw_model_test")
    args=parser.parse_args()
    require_test_target(args.base_url, args.project)
    check(Context(args.base_url,args.project))
