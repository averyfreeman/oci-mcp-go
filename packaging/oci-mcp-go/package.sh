#!/bin/sh
set -eu

if [ "$#" -ne 3 ]; then
  echo "usage: $0 GOOS GOARCH OUTPUT_DIRECTORY" >&2
  exit 2
fi

target_os=$1
target_arch=$2
output=$3
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo_root=$(CDPATH= cd -- "$script_dir/../.." && pwd)

case "$target_os" in
  linux|darwin) ;;
  *) echo "unsupported GOOS: $target_os" >&2; exit 2 ;;
esac
case "$target_arch" in
  amd64|arm64) ;;
  *) echo "unsupported GOARCH: $target_arch" >&2; exit 2 ;;
esac

python3 "$script_dir/sync_skills.py" --check
python3 "$script_dir/validate.py"

output_parent=$(dirname -- "$output")
output_name=$(basename -- "$output")
mkdir -p "$output_parent"
output_parent=$(CDPATH= cd -- "$output_parent" && pwd)
destination="$output_parent/$output_name"
if [ -e "$destination" ]; then
  echo "output directory already exists: $destination" >&2
  exit 1
fi

temporary=$(mktemp -d "$output_parent/.oci-mcp-go-package.XXXXXX")
cleanup() { rm -rf "$temporary"; }
trap cleanup EXIT HUP INT TERM

plugin_root="$temporary/plugin"
mkdir -p "$plugin_root/bin"
cp "$script_dir/plugin.json" "$script_dir/mcp.json" "$script_dir/README.md" "$plugin_root/"
cp -R "$script_dir/skills" "$plugin_root/skills"
cp "$repo_root/LICENSE" "$repo_root/NOTICE" "$plugin_root/"

(cd "$repo_root/go" && CGO_ENABLED=0 GOOS="$target_os" GOARCH="$target_arch" go build -trimpath -o "$plugin_root/bin/oci-mcp-go" ./cmd/oci-mcp-go)
chmod 755 "$plugin_root/bin/oci-mcp-go"

python3 "$script_dir/validate.py" --package "$plugin_root" --require-binary
mv "$plugin_root" "$destination"
echo "built portable plugin package: $destination"
