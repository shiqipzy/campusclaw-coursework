"""Local deterministic OpenAI-compatible test double used by the CI Compose override."""
import hashlib
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from time import sleep


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if self.path == "/embeddings":
            result = {"data": [
                {"index": i, "embedding": [v / 255 for v in hashlib.sha256(s.encode()).digest()]}
                for i, s in enumerate(data["input"])
            ]}
        elif self.path == "/chat/completions":
            sleep(1)
            if data.get("response_format"):
                content = json.dumps({"score": 0, "feedback": "核对等式两边是否同时减去同一个数。"}, ensure_ascii=False)
            else:
                content = "核对等式两边的运算，再把自己的结果代回等式检查。"
            result = {"choices": [{"message": {"role": "assistant", "content": content}}], "usage": {"total_tokens": 21}}
        else:
            self.send_error(404)
            return
        response = json.dumps(result).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(response)))
        self.end_headers()
        self.wfile.write(response)


ThreadingHTTPServer(("0.0.0.0", 8070), Handler).serve_forever()
