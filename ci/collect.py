"""Collect the one pair built in this invocation. Never guess from old OUT_DIRs."""
import hashlib
import json
from pathlib import Path
import shutil
import sys

log, out = map(Path, sys.argv[1:])
exe = []
libs = []
with log.open(encoding="utf-8") as messages:
    for line in messages:
        obj = json.loads(line)
        if obj["reason"] == "compiler-artifact" and obj["target"]["name"] == "concord" and obj.get("executable"):
            exe.append(Path(obj["executable"]))
        if obj["reason"] == "build-script-executed":
            env = dict(obj["env"])
            if env.get("CONCORD_TSNET_LIBRARY") == "libconcord_tsnet.so":
                libs.append((Path(obj["out_dir"]) / env["CONCORD_TSNET_LIBRARY"],
                             env["CONCORD_TSNET_SHA256"]))
if len(exe) != 1 or len(libs) != 1:
    sys.exit(f"Expected one core and one tsnet sidecar, got {len(exe)} and {len(libs)}")
lib, pin = libs[0]
if pin != hashlib.sha256(lib.read_bytes()).hexdigest() or pin.encode("ascii") not in exe[0].read_bytes():
    sys.exit("The sidecar digest does not match the executable pin")
print(f"Verified compiled-in tsnet SHA-256 {pin}")
for src in [exe[0], lib]:
    target = out / src.name
    shutil.copyfile(src, target)
    target.chmod(0o755)
(out / "tsnet.sha256").write_text(f"{pin}  {lib.name}\n", encoding="ascii")
