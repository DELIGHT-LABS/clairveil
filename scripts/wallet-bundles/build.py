"""Maroo v0.11.1 테스트넷용 지갑 번들을 로컬에서 생성하고 검증한다. Python 3.11+."""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[2]
PINS = json.loads((ROOT / "x/privacy/client/sdk/localprover/release.json").read_bytes())
MANIFEST = "privacy_zk_manifest.json"
CIRCUITS = {
    "deposit-audit-field-u128-v1": "deposit",
    "joinsplit-2x2-audit-field-u128-v1": "transfer",
    "spend-audit-field-u128-v1": "withdraw",
}


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def check_pin(path):
    pin = PINS[path.name]
    if path.stat().st_size != pin["size"] or digest(path) != pin["sha256"]:
        raise ValueError(f"Maroo v0.11.1 파일 불일치 {path.name}")


def archive(output, paths, compression=zipfile.ZIP_STORED):
    # ZIP 시간, 권한, 경로를 빌드 머신과 무관하게 고정한다.
    with zipfile.ZipFile(output, "w") as z:
        for path in paths:
            info = zipfile.ZipInfo(path.name)
            info.compress_type = compression
            info.create_system = 3
            info.external_attr = 0o100644 << 16
            with path.open("rb") as src, z.open(info, "w") as dst:
                shutil.copyfileobj(src, dst)
    # 실제로 패키징된 바이트를 검증한다. 입력 파일 경로를 다시 신뢰하지 않는다.
    with zipfile.ZipFile(output) as z:
        if z.namelist() != [p.name for p in paths]:
            raise ValueError(f"잘못된 ZIP 구성 {output.name}")
        for path in paths:
            expected = PINS[path.name]["sha256"] if path.name in PINS else digest(path)
            with z.open(path.name) as f:
                if hashlib.file_digest(f, "sha256").hexdigest() != expected:
                    raise ValueError(f"번들 내부 파일 불일치 {path.name}")


def build_parts(source, dest, encoding, converter, work):
    manifest = source / MANIFEST
    check_pin(manifest)
    data = json.loads(manifest.read_bytes())
    groups = {"common": [manifest], **{name: [] for name in CIRCUITS.values()}}
    for item in data["artifacts"]:
        kind = item["artifact_type"]
        group = "common" if kind == "verifying_key" else CIRCUITS.get(item["circuit_id"])
        if group is None:
            continue
        name = item["filename"]
        if PINS[name]["sha256"] != item["sha256"]:
            raise ValueError(f"원본 manifest와 핀 불일치 {name}")
        path = source / name
        check_pin(path)
        if encoding == "raw" and kind == "proving_key":
            raw = work / path.with_suffix(".raw.bin").name
            subprocess.run([converter, path, raw, item["sha256"]], check=True)
            check_pin(raw)
            path = raw
        groups[group].append(path)

    parts = dest / encoding
    parts.mkdir()
    index = {"release": "maroo-v0.11.1", "circuit_set_id": data["active_set_id"],
             "manifest_sha256": PINS[MANIFEST]["sha256"], "pk_encoding": encoding, "parts": {}}
    compression = zipfile.ZIP_STORED if encoding == "raw" else zipfile.ZIP_DEFLATED
    for group, paths in groups.items():
        part = parts / f"{group}.zip"
        archive(part, paths, compression)
        entry = {"file": part.name, "size": part.stat().st_size, "sha256": digest(part),
                 "files": [{"name": p.name, "size": PINS[p.name]["size"],
                            "sha256": PINS[p.name]["sha256"]} for p in paths]}
        if group != "common":
            entry["circuit_id"] = next(cid for cid, name in CIRCUITS.items() if name == group)
        index["parts"][group] = entry
    index_path = parts / "index.json"
    index_path.write_bytes((json.dumps(index, indent=2) + "\n").encode())
    archive(dest / f"mobile-{encoding}.zip",
            [*(parts / f"{g}.zip" for g in groups), index_path])


def build(source, output):
    if output.exists():
        raise FileExistsError(f"새 출력 경로를 사용하세요 {output}")
    check_pin(source / MANIFEST)
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output.parent) as temp:
        work = Path(temp).resolve()
        dest = work / "out"
        dest.mkdir()
        converter = work / "rawkey"
        subprocess.run(["go", "build", "-mod=readonly", "-o", converter, "./scripts/wallet-bundles/rawkey"],
                       cwd=ROOT, check=True)
        for encoding in ("compressed", "raw"):
            build_parts(source, dest, encoding, converter, work)
        files = sorted(p for p in dest.rglob("*") if p.is_file())
        (dest / "SHA256SUMS").write_text("".join(f"{digest(p)}  {p.relative_to(dest)}\n" for p in files))
        dest.rename(output)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    build(args.source, args.output)
