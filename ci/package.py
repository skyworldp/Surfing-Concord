"""Stage a module from an allowlist; never archive the build checkout or device state."""
import hashlib
import os
from pathlib import Path, PurePosixPath
import subprocess
import sys
from zipfile import ZipFile, ZipInfo, ZIP_DEFLATED, ZIP_STORED

ROOT = Path(__file__).resolve().parents[1]
OUT = Path(os.environ.get("OUT_DIR", ROOT/"dist"))
SRC = Path(os.environ.get("CONCORD_SRC", ROOT/"concord"))
target = os.environ.get("TARGET", "aarch64-linux-android")
abi, label = {"aarch64-linux-android": ("arm64-v8a", "arm64"),
              "x86_64-linux-android": ("x86_64", "x86_64-wsa")}[target]
out = OUT/f"Surfing-Concord-{label}.zip"
zash = Path(os.environ.get("ZASH_ZIP", ROOT/"build/zash-dist.zip"))
zash_sha = "1f91c014e61e768240a86ad0a9bd565b247ec5a0e26b125fb5d19076682905b7"
apk_sha = "d55ae1aa29cd8cc86154b8de69fc65e1ec6cccccc9e131802b3c5b315822756b"
# Unmodified Magisk v31.1 lib/arm64-v8a/libbusybox.so. See BusyBox-NOTICE.md.
bb_sha = "4d60ab3f5a59ebb2ca863f2f514e6924401b581e9b64f602665c008177626651"
apk = ROOT/"app/version/com.github.surfing/SurfingTile_7.3.0_release.apk"
files = {}
def add(name, data, mode=0o644):
    if name.startswith("/") or ".." in PurePosixPath(name).parts or "\\" in name or name in files:
        raise ValueError(f"Unexpected path {name}")
    files[name] = data, mode

def digest(data):
    return hashlib.sha256(data).hexdigest()

if not zash.exists():
    zash.parent.mkdir(exist_ok=True, parents=True)
    subprocess.run(["curl", "-fLsS", "--retry", "4", "-o", str(zash),
                    "https://github.com/Zephyruso/zashboard/releases/download/v3.30.0/dist.zip"],check=True)
if digest(zash.read_bytes())!=zash_sha or digest(apk.read_bytes())!=apk_sha:
    sys.exit("Invalid dashboard or SurfingTile digest")

for name in ["module.prop","service.sh","Surfing_service.sh","customize.sh","uninstall.sh","LICENSE"]:
    data = (ROOT/name).read_bytes()
    if name=="module.prop":
        data=data.replace(b"version=v1.0.0",f"version=v1.0.0-{label}".encode())
    add(name,data,0o755 if name.endswith(".sh") else 0o644)
add("Concord-NOTICES.md",(SRC/"THIRD_PARTY_NOTICES.md").read_bytes())
add("SurfingTile.apk",apk.read_bytes())
add("abi.txt",f"{abi}\n".encode())
for tree in ["META-INF","box_bll","webroot"]:
    for path in sorted((ROOT/tree).rglob("*")):
        if path.is_symlink():
            sys.exit(f"Refusing to package symlink {path}")
        if not path.is_file() or path.name==".gitkeep":continue
        name=path.relative_to(ROOT).as_posix()
        if name.startswith("box_bll/bin/"):continue
        if name.startswith(("box_bll/run/", "box_bll/clash/tailscale/", "box_bll/clash/proxies/")) or name.endswith((".bak",".db",".log")):
            sys.exit(f"Unexpected runtime state: {name}")
        mode=0o755 if name.startswith("box_bll/scripts/") or name.endswith("update-binary") else 0o644
        data=path.read_bytes()
        if mode==0o755 and b"\r" in data:sys.exit(f"CRLF in {name}")
        if name in {"box_bll/scripts/box.config","box_bll/clash/config.yaml"}:mode=0o600
        add(name,data,mode)

with ZipFile(zash) as z:
    for info in z.infolist():
        if info.is_dir() or not info.filename.startswith("dist/"):continue
        add("box_bll/clash/webroot/Zash/"+info.filename[5:],z.read(info))
if "box_bll/clash/webroot/Zash/index.html" not in files:sys.exit("Missing dashboard")
pair=["concord","libconcord_tsnet.so"]
payload=pair+["scctl"]
for name in payload:
    data=(OUT/name).read_bytes()
    if data[:6]!=b"\x7fELF\x02\x01" or int.from_bytes(data[18:20],"little")!={"arm64-v8a":183,"x86_64":62}[abi]:
        sys.exit("Unexpected binary architecture: "+name)
    add("box_bll/bin/"+name,data,0o755)
if label=="arm64":
    data=(ROOT/"box_bll/bin/busybox").read_bytes()
    if digest(data)!=bb_sha:sys.exit("Invalid bundled BusyBox digest")
    for notice in ("BusyBox-NOTICE.md", "BusyBox-LICENSE.txt"):
        add(notice, (ROOT/"docs"/notice).read_bytes())
    add("box_bll/bin/busybox",data,0o755)
    payload.append("busybox")
libhash=digest(files["box_bll/bin/libconcord_tsnet.so"][0])
if libhash.encode() not in files["box_bll/bin/concord"][0] or (OUT/"tsnet.sha256").read_text().split()[0]!=libhash:
    sys.exit("Core/tsnet pin mismatch")
def sums(items):
    return "".join(f"{digest(files['box_bll/bin/'+name][0])}  {name}\n" for name in items).encode()
add("box_bll/bin/concord.sha256",sums(pair))
add("box_bll/bin/payload.sha256",sums(payload))

with ZipFile(out,"w") as z:
    for name,(data,mode) in sorted(files.items()):
        i=ZipInfo(name,(2026,1,1,0,0,0))
        i.create_system=3
        i.external_attr=(0o100000|mode)<<16
        z.writestr(i,data,compress_type=ZIP_STORED if name.endswith((".apk",".mrs")) else ZIP_DEFLATED,compresslevel=6)
with ZipFile(out) as z:
    if z.testzip() is not None:sys.exit("ZIP integrity check failed")
    for name in ["module.prop","customize.sh","META-INF/com/google/android/update-binary",
                 "box_bll/scripts/webui_api.sh","webroot/index.html","webroot/app.js","webroot/style.css","SurfingTile.apk"]:
        z.getinfo(name)
    for name in pair+["scctl"]:
        if z.read("box_bll/bin/"+name)!=(OUT/name).read_bytes():sys.exit("Binary was modified")
(OUT/"SHA256SUMS").write_bytes(sums(pair+["scctl"])+f"{digest(out.read_bytes())}  {out.name}\n".encode())
print(f"{out.name}  {len(files)} files, {out.stat().st_size} bytes, verified")
