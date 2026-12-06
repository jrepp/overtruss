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

class BundleReader(HTMLParser):
    """Reads the overtruss/map/v1 bundle from the page's data slot."""
    def handle_starttag(self, tag, attrs):
        self.slot = tag == "script" and dict(attrs).get("id") == "overtruss-map"

    def handle_data(self, data):
        if self.slot:
            self.bundle = json.loads(data)

    def handle_endtag(self, tag):
        if tag == "script":
            self.slot = False

page = Path("report.html").read_text()
reader = BundleReader()
reader.slot = False
reader.feed(page)
bundle = reader.bundle
assert bundle["schema"] == "overtruss/map/v1" and bundle["language"] == "go"
result = bundle["result"]
assert result["kind"] == "audit" and result["scope"]["whole"]
assert bundle["totals"] == {"files": 2, "lines": 2}, bundle["totals"]
units = {unit["id"]: unit for unit in bundle["units"]}
assert set(units) == {".", "lib"}, sorted(units)
assert units["."]["depends_on"] == ["lib"] and units["lib"]["depends_on"] == []
assert bundle["vocabulary"]["unit"]["plural"] == "packages"
assert '<h1 id="project"></h1>' in page
assert 'id="family-radar"' in page and 'id="file-tiles"' in page
assert 'POL-ARC-10' not in page
assert result["outcomes"] and result["excluded"]
PYTHON
