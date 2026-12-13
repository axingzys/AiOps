#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

missing_files=(
  "Dockerfile.volume-browser-helper"
  "cmd/volume-browser-helper/main.go"
  "plugins/kubernetes/server/volume_browser_handler.go"
  "web/src/views/kubernetes/VolumeBrowserAddon.vue"
  "web/src/views/kubernetes/components/VolumeBrowserDialog.vue"
)

for path in "${missing_files[@]}"; do
  if [[ -e "$path" ]]; then
    echo "storage no-helper check failed: legacy file still exists: $path" >&2
    exit 1
  fi
done

frontend_patterns=(
  "/addons/volume-browser"
  "getVolumeBrowserStatus"
  "VolumeBrowserDialog"
  "VolumeBrowserAddon"
  "volumeBrowserStatus"
  "helperImage"
  "usageSource = helper"
)

if command -v rg >/dev/null 2>&1; then
  for pattern in "${frontend_patterns[@]}"; do
    if rg -n --fixed-strings "$pattern" web/src; then
      echo "storage no-helper check failed: forbidden frontend pattern: $pattern" >&2
      exit 1
    fi
  done
elif command -v python3 >/dev/null 2>&1; then
  python3 - "${frontend_patterns[@]}" <<'PY'
import pathlib, sys
patterns = sys.argv[1:]
for path in pathlib.Path("web/src").rglob("*"):
    if not path.is_file():
        continue
    try:
        text = path.read_text(encoding="utf-8", errors="ignore")
    except OSError:
        continue
    for pat in patterns:
        if pat in text:
            sys.stderr.write(f"storage no-helper check failed: forbidden frontend pattern {pat!r} in {path}\n")
            sys.exit(1)
PY
else
  echo "storage no-helper check failed: neither rg nor python3 is installed" >&2
  exit 1
fi

# Generic permission names are checked only in storage code; database browsing
# also uses canBrowse and is unrelated to volume file access.
storage_patterns=(
  "canBrowse"
  "volumeBrowserStatus"
  "helperImage"
  "usageSource = helper"
  "opshub-volume-browser"
  "pods/create"
  "pods/exec"
)

storage_paths=(
  "plugins/kubernetes/plugin.go"
  "plugins/kubernetes/server/storage_overview_handler.go"
  "plugins/kubernetes/service/storage_overview_service.go"
  "plugins/kubernetes/service/storage_read_budget.go"
  "plugins/kubernetes/service/storage_workbench_v2.go"
  "plugins/kubernetes/server/storage_workbench_v2_handler.go"
  "web/src/views/kubernetes/storage-workbench"
  "web/src/views/kubernetes/Storage.vue"
  "web/src/views/kubernetes/components/storage"
  "web/src/views/kubernetes/storage-components"
)

while IFS= read -r storage_file; do
  storage_paths+=("$storage_file")
done < <(find plugins/kubernetes/service plugins/kubernetes/server -maxdepth 1 -type f -name 'storage_*.go' ! -name '*_test.go' | sort)

if command -v rg >/dev/null 2>&1; then
  for pattern in "${storage_patterns[@]}"; do
    if rg -n --fixed-strings "$pattern" "${storage_paths[@]}"; then
      echo "storage no-helper check failed: forbidden storage pattern: $pattern" >&2
      exit 1
    fi
  done

  if rg -U -n '\.Pods\([^)]*\)\s*\.\s*(Create|Update|Patch|Delete|DeleteCollection)\(|SubResource\("exec"\)|NewSPDYExecutor' "${storage_paths[@]}"; then
    echo "storage no-helper check failed: Pod mutation or exec SDK use" >&2
    exit 1
  fi
else
  python3 - "${storage_paths[@]}" -- "${storage_patterns[@]}" <<'PY'
import pathlib, re, sys
args = sys.argv[1:]
sep = args.index("--")
roots, patterns = args[:sep], args[sep + 1:]
rx = re.compile(r'\.Pods\([^)]*\)\s*\.\s*(Create|Update|Patch|Delete|DeleteCollection)\(|SubResource\("exec"\)|NewSPDYExecutor', re.M)
files = []
for item in roots:
    p = pathlib.Path(item)
    if p.is_file():
        files.append(p)
    elif p.is_dir():
        files.extend(x for x in p.rglob("*") if x.is_file())
for f in files:
    text = f.read_text(encoding="utf-8", errors="ignore")
    for pat in patterns:
        if pat in text:
            sys.stderr.write(f"storage no-helper check failed: forbidden storage pattern {pat!r} in {f}\n")
            sys.exit(1)
    if rx.search(text):
        sys.stderr.write(f"storage no-helper check failed: Pod mutation or exec SDK use in {f}\n")
        sys.exit(1)
PY
fi

echo "storage no-helper check passed"
