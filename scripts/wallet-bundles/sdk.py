"""현재 로컬 커밋에서 휴대용 지갑 Go 모듈을 추출하고 별도 모듈에서도 빌드한다."""
import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import zipfile

from build import ROOT

MODULE = "github.com/DELIGHT-LABS/clairveil"
ENTRY = "./x/privacy/client/sdk/wallet"
TARGETS = ("linux/amd64", "darwin/arm64", "android/arm64", "ios/arm64", "js/wasm")
TESTS = {"client/sdk/wallet", "client/sdk/localprover", "client/sdk/prover", "protocol/address",
         "crypto/internal/ctbn254/secretprofile"}
ENV = {**os.environ, "GOWORK": "off", "GOPROXY": "off", "CGO_ENABLED": "0", "GOFLAGS": "-mod=readonly"}


def target(pair):
    system, arch = pair.split("/")
    return {**ENV, "GOOS": system, "GOARCH": arch}


def package_files(src, dest):
    # Include both profile variants. Never include a replacement module or
    # silently pick up untracked files, build caches, app sources or keys.
    packages, versions, imports = {}, {}, set()
    template = ('{{if .Module}}{{.ImportPath}}|{{.Module.Path}}|{{.Module.Version}}|'
                '{{if .Module.Replace}}replacement{{end}}|{{join .Imports " "}}{{end}}')
    for pair in TARGETS:
        for tags in ("", "clairveil_wallet"):
            lines = subprocess.check_output(["go", "list", "-deps", "-tags=" + tags, "-f", template, ENTRY],
                                            cwd=src, env=target(pair), text=True)
            for line in lines.splitlines():
                if not line:
                    continue
                pkg, module, version, replaced, deps = line.split("|")
                if replaced or (module != MODULE and not version):
                    raise ValueError(f"외부 경로 의존성 {module}")
                packages[pkg] = module
                if module == MODULE:
                    imports.update(deps.split())
                else:
                    versions[module] = version

    for pkg, module in packages.items():
        if module != MODULE:
            continue
        rel = Path(pkg.removeprefix(MODULE + "/"))
        name = str(rel.relative_to("x/privacy"))
        for f in (src / rel).iterdir():
            if not f.is_file():
                continue
            if f.name.endswith("_test.go") and name not in TESTS:
                continue
            if f.suffix in {".go", ".s", ".h", ".md"} or f.name.startswith(("LICENSE", "COPYRIGHT")) or f.name in {"GENERATOR.json", "release.json"}:
                copy(src, dest, f.relative_to(src))
        if name in TESTS and (src / rel / "testdata").is_dir():
            for f in (src / rel / "testdata").glob("*.json"):
                copy(src, dest, f.relative_to(src))
    for f in ("LICENSE", "NOTICE", "proto/clairveil/privacy/v2/tx.proto", "proto/clairveil/privacy/v2/query.proto",
              "scripts/wallet-bundles/README.md", "scripts/wallet-bundles/README-kr.md"):
        copy(src, dest, f)
    direct = {packages[p] for p in imports if p in packages}
    version_line = next(line for line in (src / "go.mod").read_text().splitlines() if line.startswith("go "))
    config = [f"module {MODULE}", "", version_line, "", "require ("]
    for mod, version in sorted(versions.items()):
        config.append(f"\t{mod} {version}" + ("" if mod in direct else " // indirect"))
    (dest / "go.mod").write_text("\n".join(config + [")", ""]))
    sums = []
    for line in (src / "go.sum").read_text().splitlines():
        module, version, _ = line.split()
        if versions.get(module) == version.removesuffix("/go.mod"):
            sums.append(line)
    (dest / "go.sum").write_text("\n".join(sums) + "\n")


def copy(src, dest, rel):
    (dest / rel).parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(src / rel, dest / rel)


def verify(dest):
    subprocess.run(["go", "test", "-count=1", "./..."], cwd=dest, env=ENV, check=True)
    for pair in TARGETS:
        subprocess.run(["go", "build", "-tags=clairveil_wallet", "./..."], cwd=dest, env=target(pair), check=True)
    # An independent wallet module must consume the source without root
    # go.mod replacements. Build the complete call surface through its SDK.
    consumer = dest.parent / "consumer"
    consumer.mkdir()
    version_line = next(line for line in (dest / "go.mod").read_text().splitlines() if line.startswith("go "))
    (consumer / "go.mod").write_text(
        f"module wallet.example/smoke\n\n{version_line}\n\nrequire {MODULE} v0.0.0\nreplace {MODULE} => ../wallet-go\n")
    shutil.copyfile(dest / "go.sum", consumer / "go.sum")
    shutil.copyfile(dest / "example.go.txt", consumer / "wallet.go")
    subprocess.run(["go", "build", "-mod=mod", "."], cwd=consumer, env=ENV, check=True)
    for pair in TARGETS:
        subprocess.run(["go", "build", "-tags=clairveil_wallet", "."], cwd=consumer, env=target(pair), check=True)
    print("PASS 독립 Go 모듈", *TARGETS)


def vendor(dest):
    subprocess.run(["go", "mod", "vendor"], cwd=dest, env=ENV, check=True)
    # Call the selected toolchain directly, with a fresh empty module cache.
    goroot = subprocess.check_output(["go", "env", "GOROOT"], cwd=dest, env=ENV, text=True).strip()
    go = str(Path(goroot) / "bin/go")
    settings = {"GOFLAGS": "-mod=vendor", "GOTOOLCHAIN": "local",
                "GOMODCACHE": str(dest.parent / "empty-cache")}
    subprocess.run([go, "test", "-count=1", "./..."], cwd=dest, env={**ENV, **settings}, check=True)
    for pair in TARGETS:
        subprocess.run([go, "build", "-tags=clairveil_wallet", "./..."], cwd=dest,
                       env={**target(pair), **settings}, check=True)
    print("PASS vendor", *TARGETS)


def build(output, offline):
    output = output.resolve()
    if output.exists():
        raise FileExistsError(output)
    commit = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    with tempfile.TemporaryDirectory() as tmp:
        base = Path(tmp)
        source, dest = base / "checkout", base / "wallet-go"
        data = subprocess.check_output(["git", "archive", commit], cwd=ROOT)
        with tarfile.open(fileobj=io.BytesIO(data)) as tar:
            tar.extractall(source, filter="data")
        package_files(source, dest)
        templates = source / "scripts/wallet-bundles"
        # Move both guides to the module root and keep their links relative to it.
        guides = {"SDK.md": "README.md", "SDK.ko.md": "README-kr.md"}
        for name, readme in guides.items():
            guide = (templates / name).read_text(encoding="utf-8")
            guide = guide.replace("](../../x/", "](x/").replace("](consumer.go.txt)", "](example.go.txt)")
            for source_name, archive_name in guides.items():
                guide = guide.replace(f"]({source_name})", f"]({archive_name})")
            (dest / readme).write_text(guide, encoding="utf-8")
        shutil.copyfile(templates / "consumer.go.txt", dest / "example.go.txt")
        pins = json.loads((dest / "x/privacy/client/sdk/localprover/release.json").read_bytes())
        info = {"base": "v0.6.1", "commit": commit, "module": MODULE, "profile": "clairveil_wallet",
                "vendor": offline, "artifact_manifest_sha256": pins["privacy_zk_manifest.json"]["sha256"]}
        (dest / "BUILD.json").write_text(json.dumps(info, indent=2) + "\n")
        verify(dest)
        if offline:
            vendor(dest)
        paths = sorted(f for f in dest.rglob("*") if f.is_file())
        archive = base / "wallet-go.zip"
        with zipfile.ZipFile(archive, "w") as z:
            for f in paths:
                zi = zipfile.ZipInfo(str(f.relative_to(base)))
                zi.create_system, zi.external_attr = 3, 0o100644 << 16
                z.writestr(zi, f.read_bytes(), compress_type=zipfile.ZIP_DEFLATED)
        with zipfile.ZipFile(archive) as z:
            for f in paths:
                if z.read(str(f.relative_to(base))) != f.read_bytes():
                    raise ValueError(f"패키지 검증 실패 {f.name}")
        output.parent.mkdir(parents=True, exist_ok=True)
        with output.open("xb") as dst, archive.open("rb") as src:
            shutil.copyfileobj(src, dst)
        print(hashlib.sha256(output.read_bytes()).hexdigest(), output.name)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    parser.add_argument("--vendor", action="store_true", help="독립 빌드용 의존 소스와 라이선스 포함")
    args = parser.parse_args()
    build(args.output, args.vendor)
