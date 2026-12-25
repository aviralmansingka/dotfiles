import json
import re
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

NOW = "2026-12-24T12:00:00Z"
PAGE = {"hasNextPage": False, "endCursor": ""}
PROJECTS = [
    ("p-soc2", "SOC2 Type I", "In Progress", "started"),
    ("p-billing", "Billing & invoices", "In Progress", "started"),
    ("p-security", "Security reviews", "Planned", "planned"),
    ("p-old", "Old launch", "Completed", "completed"),
]
LABEL = {"id": "l-mission", "name": "mission", "parent": None}


def issue(number, title, project):
    return {
        "id": f"i-{number}",
        "identifier": f"LAB-{number}",
        "url": f"https://linear.app/lab/issue/LAB-{number}",
        "title": title,
        "description": "## Goal\nShow which project this lands in.",
        "updatedAt": NOW,
        "subIssueSortOrder": 0,
        "state": {"id": "todo", "name": "Todo", "type": "unstarted"},
        "assignee": None,
        "labels": {"nodes": [LABEL]},
        "parent": None,
        "project": project and {"id": project},
        "children": {"nodes": []},
    }


ISSUES = [
    issue(1, "Access review", "p-soc2"),
    issue(2, "Evidence folder", "p-soc2"),
    issue(3, "Retry failed charges", "p-billing"),
    issue(4, "Rename the team", None),
]


def answer(op, variables):
    if op == "MissionProjects":
        nodes = [{"id": i, "name": n, "status": {"name": s, "type": t}} for i, n, s, t in PROJECTS]
        return {"teams": {"nodes": [{"key": "LAB", "projects": {"nodes": nodes, "pageInfo": PAGE}}]}}
    if op == "MissionTeam":
        states = [{"id": "todo", "name": "Todo", "type": "unstarted", "position": 0}]
        return {"teams": {"nodes": [{"id": "team", "states": {"nodes": states}, "labels": {"nodes": [], "pageInfo": PAGE}}]}}
    if op == "MissionChanged":
        return {"issues": {"nodes": ISSUES, "pageInfo": PAGE}}
    if op == "MissionIssue":
        return {"team": {"issues": {"nodes": [i for i in ISSUES if i["id"] == variables["id"]]}}}
    if op == "MissionComments":
        return {"issue": {"comments": {"nodes": []}}}
    return None


class Linear(BaseHTTPRequestHandler):
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        op = re.match(r"\s*\w+\s+(\w+)", body["query"]).group(1)
        data = answer(op, body.get("variables") or {})
        out = {"data": data} if data else {"errors": [{"message": f"the fake is read-only: {op}"}]}
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(out).encode())

    def log_message(self, *args):
        pass


HTTPServer(("127.0.0.1", int(sys.argv[1])), Linear).serve_forever()
