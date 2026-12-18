"""현재 SDK의 6개 증명을 원본 Clairveil v0.6.1 검증기로 검사한다."""
import argparse
import io
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import zipfile

from build import PINS, ROOT, MANIFEST, check_pin

REFERENCE = "fad307abddd0daa1c880f2e423668f5c58a0e578"
PROVER = Path("x/privacy/client/sdk/localprover")


def verify(bundles, proofs=None):
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        ref = work / "reference"
        common = work / "common"
        common.mkdir()
        with zipfile.ZipFile(bundles / "compressed/common.zip") as z:
            for name, pin in PINS.items():
                if name == MANIFEST or name.endswith("_vk.bin"):
                    if z.getinfo(name).file_size != pin["size"]:
                        raise ValueError(f"파일 크기 불일치 {name}")
                    (common / name).write_bytes(z.read(name))
                    check_pin(common / name)
        snapshot = subprocess.check_output(["git", "archive", REFERENCE], cwd=ROOT)
        with tarfile.open(fileobj=io.BytesIO(snapshot)) as tar:
            tar.extractall(ref, filter="data")
        shutil.copyfile(Path(__file__).with_name("reference_test.go.txt"), ref / "x/privacy/zk/wallet_reference_test.go")
        env = {**os.environ, "GOWORK": "off", "CLAIRVEIL_WALLET_BUNDLES": str(bundles.resolve()),
               "WALLET_VECTORS": str(ROOT / PROVER / "testdata"), "WALLET_COMMON": str(common),
               "CLAIRVEIL_WALLET_TEST_PROOFS": str(proofs.resolve() if proofs else work)}
        if not proofs:
            subprocess.run(["go", "test", "-mod=readonly", "-count=1", "-v", "./"+str(PROVER)], cwd=ROOT,
                           env=env, check=True)
        subprocess.run(["go", "test", "-mod=readonly", "-count=1", "-run", "^TestWalletReferenceProofs$",
                        "-v", "./x/privacy/zk"], cwd=ref, env=env, check=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("bundles", type=Path)
    parser.add_argument("--proofs", type=Path, help="별도 환경의 합성 테스트 결과만 검사")
    args = parser.parse_args()
    verify(args.bundles, args.proofs)
