#!/usr/bin/env bash
# Exercise a downstream installation from the candidate checkout.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
consumer=$(mktemp -d)
trap 'rm -rf "$consumer"' EXIT
cd "$consumer"
export GOWORK=off
go mod init example.org/consumer
mkdir lib
echo 'package lib; func Value() int { return 1 }' > lib/lib.go
echo 'package consumer; import _ "example.org/consumer/lib"' > consumer.go
go mod edit "-replace=github.com/jrepp/overtruss=$root"
go get -tool github.com/jrepp/overtruss/cmd/overtruss@v0.0.0
go mod vendor

# Prove that tool compilation and execution use only the vendored sources.
export GOFLAGS=-mod=vendor GOPROXY=off GOMODCACHE="$consumer/empty-modcache" GOTOOLCHAIN=local
go tool overtruss llms | cmp - "$root/truss/llms.txt"
go tool overtruss manual --out manual.html
cmp manual.html "$root/truss/manual.html"
go tool overtruss graph > graph.json
python3 "$root/examples/import-impact/check.py" lib --max-dependents 1 < graph.json
status=0
python3 "$root/examples/import-impact/check.py" lib --max-dependents 0 < graph.json || status=$?
test "$status" -eq 1


go tool overtruss map --out report.html
python3 - <<'PYTHON'
from html.parser import HTMLParser
import json
from pathlib import Path

class AuditReader(HTMLParser):
    def handle_starttag(self, tag, attrs):
        self.audit = tag == "script" and dict(attrs).get("id") == "audit"

    def handle_data(self, data):
        if self.audit:
            self.result = json.loads(data)

    def handle_endtag(self, tag):
        if tag == "script":
            self.audit = False

page = Path("report.html").read_text()
reader = AuditReader()
reader.audit = False
reader.feed(page)
assert reader.result["kind"] == "audit" and reader.result["scope"]["whole"]
for label, value in [("Go lines (LOC)", 2), ("Go files", 2), ("Packages", 2), ("Internal connections", 1),
                     ("Most imports by one package", 1), ("Most importers of one package", 1)]:
    assert f"<dt>{label}</dt><dd>{value}</dd>" in page, label
assert "<h1>Truss Map</h1>" in page
assert 'id="family-radar"' in page and 'id="file-tiles"' in page
assert 'id="import-network"' in page and 'id="map-data"' in page
assert "Imported by <b>1</b>" in page and "Imports <b>1</b>" in page
assert 'POL-ARC-10' not in page
assert reader.result["outcomes"] and reader.result["excluded"]
assert 'id="pkg-lib"' in page and 'href="#pkg-lib"' in page
PYTHON
