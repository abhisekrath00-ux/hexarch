#!/bin/sh
# Generate a CycloneDX 1.5 SBOM (JSON) from go.mod. Free, no network beyond the module cache.
set -e
cd "$(dirname "$0")/.."
OUT=${1:-sbom.cdx.json}
go list -m -json all | python3 -c '
import sys,json,re
txt=sys.stdin.read()
mods=[json.loads(x) for x in re.findall(r"\{.*?\n\}", txt, re.S)]
comps=[]
for m in mods:
    if m.get("Main"): continue
    v=m.get("Version","")
    comps.append({"type":"library","name":m["Path"],"version":v,"purl":"pkg:golang/%s@%s"%(m["Path"],v)})
print(json.dumps({"bomFormat":"CycloneDX","specVersion":"1.5","version":1,
 "metadata":{"component":{"type":"application","name":"hexarch"}},"components":comps},indent=1))' > "$OUT"
echo "wrote $OUT ($(grep -c purl "$OUT") components)"
