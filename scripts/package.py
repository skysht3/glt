"""Build portable archives. Run from the repository root."""

import hashlib
import os
from pathlib import Path
import subprocess
from tempfile import TemporaryDirectory
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo


def go(env, *args):
    # Go writes UTF-8 to pipes even when the Windows locale uses CP932.
    return subprocess.check_output(["go", *args], env=env, encoding="utf-8").strip()


def notices(env):
    root = Path(go(env, "env", "GOROOT"))
    yield "Go " + go(env, "env", "GOVERSION"), root / "LICENSE"
    template = ('{{if .Module}}{{if not .Module.Main}}{{.Module.Path}} '
                '{{.Module.Version}}\t{{.Module.Dir}}{{end}}{{end}}')
    modules = go(env, "list", "-buildvcs=false", "-deps", "-mod=readonly", "-f", template, "./cmd/glt")
    for entry in sorted(set(modules.splitlines())):
        if not entry:
            continue
        name, directory = entry.split("\t")
        path = Path(directory)
        yield name, path / "LICENSE"
        # Upstream NOTICE identifies the libyaml subset and links the MIT text.
        if name.startswith("go.yaml.in/yaml/v4 "):
            yield name, Path("scripts/libyaml-MIT.txt")
        for file in sorted(path.glob("NOTICE*")):
            if file.is_file():
                yield name, file


def add(archive, path, data, mode=0o644):
    item = ZipInfo(path)
    item.create_system = 3
    item.external_attr = (0o100000 | mode) << 16
    archive.writestr(item, data, compress_type=ZIP_DEFLATED, compresslevel=9)


def package(target, arch):
    env = dict(os.environ, CGO_ENABLED="0", GOOS=target, GOARCH=arch,
               GOAMD64="v1", GOARM64="v8.0", GOWORK="off")
    exe = "glt.exe" if target == "windows" else "glt"
    licenses = "\n\n".join(
        f"{name} ({path.name})\n\n{path.read_text(encoding='utf-8')}"
        for name, path in notices(env)
    )
    own_notices = {name: Path(name).read_bytes() for name in ("LICENSE", "NOTICE")}
    dest = Path("dist", f"glt-{target}-{arch}.zip")
    with TemporaryDirectory(dir=dest.parent) as tmp:
        binary = Path(tmp, exe)
        go(env, "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
           "-ldflags=-s -w", "-o", str(binary), "./cmd/glt")
        with ZipFile(Path(tmp, dest.name), "w") as z:
            add(z, exe, binary.read_bytes(), 0o755)
            for name, content in own_notices.items():
                add(z, name, content)
            add(z, "THIRD_PARTY.txt", licenses.encode("utf-8"))
            add(z, "README.md", (
                "# GLT 1.3.2 — Go Lightweight Tools\n\n"
                f"このディレクトリで `./{exe} help` を実行します。\n"
                "既定では読み取り専用です。\n"
                "外部実行を許可するとOSの権限でファイル変更や通信が可能になります。\n\n"
                "配布ZIPの検証手順は [導入ガイド](docs/usage.md) を参照してください。\n\n"
                "- [コマンド一覧](docs/commands.md)\n"
                "- [基本操作](docs/usage.md)\n"
                "- [追加操作と権限設定](docs/operations.md)\n"
                "- [解析と変換](docs/analysis.md)\n"
                "- [性能評価](docs/performance.md)\n"
                "- [GLTのライセンス](LICENSE)\n"
                "- [著作権表示](NOTICE)\n"
                "- [第三者ライセンス](THIRD_PARTY.txt)\n"
            ).encode())
            for path in ("docs/commands.md", "docs/usage.md", "docs/operations.md", "docs/analysis.md", "docs/performance.md"):
                add(z, path, Path(path).read_bytes())
        with ZipFile(Path(tmp, dest.name)) as z:
            if z.testzip() is not None or z.read(exe) != binary.read_bytes():
                raise ValueError(f"invalid archive {dest}")
            for name, content in own_notices.items():
                if z.read(name) != content:
                    raise ValueError(f"invalid {name} in {dest}")
            if z.read("THIRD_PARTY.txt") != licenses.encode("utf-8"):
                raise ValueError(f"invalid third-party notices in {dest}")
        Path(tmp, dest.name).replace(dest)
        print(dest, binary.stat().st_size, dest.stat().st_size)
    return hashlib.sha256(dest.read_bytes()).hexdigest() + "  " + dest.name + "\n"


if __name__ == "__main__":
    Path("dist").mkdir(exist_ok=True)
    go(dict(os.environ, GOWORK="off"), "mod", "download")
    subprocess.run(["go", "mod", "verify"], check=True, env=dict(os.environ, GOWORK="off"))
    sums = [package(target, arch) for target in ("linux", "windows")
            for arch in ("amd64", "arm64")]
    Path("dist/SHA256SUMS").write_bytes("".join(sums).encode("ascii"))
