#!/usr/bin/env bash
# Rebuild the pinned browser backend; normal app builds use the checked-in tgz.
set -euo pipefail

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
project_dir=$(cd -- "$script_dir/../.." && pwd)
source_dir=${IRONRDP_SOURCE_DIR:-"$project_dir/.docker-build/ironrdp-performance"}
revision=e45f68c7e52297ca50d33b44c0ace36c9940fbe6
version=0.7.0-opshub.2

for tool in git cargo wasm-pack npm python3; do
  command -v "$tool" >/dev/null || { echo "Missing build tool: $tool" >&2; exit 1; }
done
if [[ ! -d "$source_dir/.git" ]]; then
  git clone --depth 1 --branch npm-iron-remote-desktop-rdp-v0.7.0 \
    https://github.com/Devolutions/IronRDP.git "$source_dir"
fi
[[ $(git -C "$source_dir" rev-parse HEAD) == "$revision" ]] || {
  echo 'IronRDP source revision does not match the pinned release' >&2; exit 1;
}
if git -C "$source_dir" apply --check "$script_dir/performance-flags.patch" 2>/dev/null; then
  git -C "$source_dir" apply "$script_dir/performance-flags.patch"
else
  # Allow repeated builds only when our exact patch is already applied.
  git -C "$source_dir" apply --reverse --check "$script_dir/performance-flags.patch"
fi
git -C "$source_dir" diff --binary --exit-code -- Cargo.lock web-client/iron-remote-desktop-rdp/package-lock.json
python3 - "$source_dir" "$script_dir/performance-flags.patch" <<'PY'
import pathlib, subprocess, sys
actual = subprocess.check_output(['git', '-C', sys.argv[1], 'diff', '--binary'])
if actual != pathlib.Path(sys.argv[2]).read_bytes():
    raise SystemExit('Unexpected changes in the IronRDP checkout; use a clean pinned checkout')
PY

export RUSTUP_TOOLCHAIN=1.89.0
export CARGO_BUILD_JOBS=${CARGO_BUILD_JOBS:-4}
export BINARYEN_CORES=${BINARYEN_CORES:-2}
export RUSTFLAGS='-Ctarget-feature=+simd128,+bulk-memory --cfg getrandom_backend="wasm_js"'
(
  cd "$source_dir/crates/ironrdp-web"
  wasm-pack build --target web --release --locked
)

# Follow upstream xtask's Vite URL adaptation, without building unrelated UIs.
python3 - "$source_dir" <<'PY'
import pathlib, sys
path = pathlib.Path(sys.argv[1]) / 'crates/ironrdp-web/pkg/ironrdp_web.js'
source = path.read_text()
needle = "new URL('ironrdp_web_bg.wasm', import.meta.url)"
if source.count(needle) != 1:
    raise SystemExit('Unexpected wasm-bindgen loader; review the upstream change')
path.write_text("import wasmUrl from './ironrdp_web_bg.wasm?url';\n\n" + source.replace(needle, 'wasmUrl'))
PY
(
  cd "$source_dir/web-client/iron-remote-desktop-rdp"
  npm ci --ignore-scripts --no-audit --no-fund
  npm run build-alone
)

mkdir -p "$project_dir/web/third-party"
python3 - "$source_dir" "$script_dir" "$version" <<'PY'
import hashlib, json, pathlib, shutil, sys
root, scripts = map(pathlib.Path, sys.argv[1:3])
dist = root / 'web-client/iron-remote-desktop-rdp/dist'
manifest = json.loads((dist / 'package.json').read_text())
manifest['version'] = sys.argv[3]
manifest['files'] = ['iron-remote-desktop-rdp.js', 'index.d.ts', 'LICENSE-MIT', 'LICENSE-APACHE', 'OPSHUB-BUILD.json']
(dist / 'package.json').write_text(json.dumps(manifest, indent=2) + '\n')
for name in ('LICENSE-MIT', 'LICENSE-APACHE'):
    shutil.copyfile(root / name, dist / name)
(dist / 'OPSHUB-BUILD.json').write_text(json.dumps({
    'upstream': 'https://github.com/Devolutions/IronRDP',
    'revision': 'e45f68c7e52297ca50d33b44c0ace36c9940fbe6',
    'upstreamNpmVersion': '0.7.0',
    'patchSha256': hashlib.sha256((scripts / 'performance-flags.patch').read_bytes()).hexdigest(),
    'cargoLockSha256': hashlib.sha256((root / 'Cargo.lock').read_bytes()).hexdigest(),
}, indent=2) + '\n')
PY
(
  cd "$source_dir/web-client/iron-remote-desktop-rdp/dist"
  npm pack --pack-destination "$project_dir/web/third-party"
)
