#!/usr/bin/env bash
# Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source "$ROOT/scripts/dddk"

TEST_DIR="$ROOT/build/test-config-runtime-$$"
trap 'rm -rf "$TEST_DIR"' EXIT
mkdir -p "$TEST_DIR/home" "$TEST_DIR/project"

fail() {
	printf '%s\n' "$1" >&2
	exit 1
}

assert_eq() {
	[[ "$1" == "$2" ]] || fail "expected '$2', got '$1'"
}

HOME="$TEST_DIR/home"
DDK_PROJ_CFG="$TEST_DIR/project/.dddk-config"

cat > "$DDK_PROJ_CFG" <<'EOF'
# Project-local Droid DDK configuration.
version=android15-6.6
mode=docker
source=github
EOF

DDK_VER=""
DROID_DDK_MODE=""
DROID_DDK_SLIM=false
SOURCE=""
load_proj_cfg
assert_eq "$DDK_VER" android15-6.6
assert_eq "$DROID_DDK_MODE" docker
assert_eq "$SOURCE" github
assert_eq "$DROID_DDK_SLIM" false

printf 'version=android16-6.12\nmode=docker\nsource=github\nslim=true\n' > "$DDK_PROJ_CFG"
load_proj_cfg
assert_eq "$DROID_DDK_SLIM" true

printf 'version=android15-6.6\nmode=docker\nunknown=value\nsource=github\n' > "$DDK_PROJ_CFG"
if (load_proj_cfg >/dev/null 2>&1); then
	fail 'unknown configuration key was accepted'
fi

printf 'version=android15-6.6\nmode=docker\nsource=github\nslim=true\nslim=false\n' > "$DDK_PROJ_CFG"
if (load_proj_cfg >/dev/null 2>&1); then
	fail 'duplicate slim configuration was accepted'
fi

printf 'version=android15-6.6\nmode=docker\nsource=github\nslim=invalid\n' > "$DDK_PROJ_CFG"
if (load_proj_cfg >/dev/null 2>&1); then
	fail 'invalid slim configuration was accepted'
fi

printf 'mode=docker\nsource=github\n' > "$DDK_PROJ_CFG"
if (load_proj_cfg >/dev/null 2>&1); then
	fail 'incomplete configuration was accepted'
fi

DDK_VER=android16-6.12
DROID_DDK_MODE=docker
DROID_DDK_SLIM=true
SOURCE=github
write_proj_cfg
assert_eq "$(cat "$DDK_PROJ_CFG")" $'version=android16-6.12\nmode=docker\nsource=github\nslim=true'
[[ ! -e "$HOME/.droid-ddk/source" ]] || fail 'legacy source file was created'
[[ ! -e "$HOME/.droid-ddk/mode" ]] || fail 'legacy mode file was created'

mkdir -p "$TEST_DIR/bin"
cat > "$TEST_DIR/bin/docker" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$DDDK_DOCKER_LOG"
EOF
chmod 0755 "$TEST_DIR/bin/docker"
(
	cd "$TEST_DIR/project"
	DDDK_DOCKER_LOG="$TEST_DIR/docker.log" \
		PATH="$TEST_DIR/bin:$PATH" \
		HOME="$HOME" \
		"$ROOT/scripts/dddk" build > "$TEST_DIR/build.stdout"
)
grep -Fq 'Using target from .dddk-config: android16-6.12' "$TEST_DIR/build.stdout" || \
	fail 'project config version was not selected as the default target'
grep -Fq 'ghcr.io/feicong/droid-ddk-min:android16-6.12' "$TEST_DIR/docker.log" || \
	fail 'slim project config was not used for the build image'

printf 'version=android18-7.3\nmode=docker\nsource=github\nslim=true\n' > "$DDK_PROJ_CFG"
load_proj_cfg
assert_eq "$DDK_VER" android18-7.3
assert_eq "$DROID_DDK_SLIM" true
: > "$TEST_DIR/docker.log"
(
	cd "$TEST_DIR/project"
	DDDK_DOCKER_LOG="$TEST_DIR/docker.log" \
		PATH="$TEST_DIR/bin:$PATH" \
		HOME="$HOME" \
		"$ROOT/scripts/dddk" build > "$TEST_DIR/build-a18.stdout"
)
grep -Fq 'Using target from .dddk-config: android18-7.3' "$TEST_DIR/build-a18.stdout" || \
	fail 'android18-7.3 project config version was not selected'
grep -Fq 'ghcr.io/feicong/droid-ddk-min:android18-7.3' "$TEST_DIR/docker.log" || \
	fail 'android18-7.3 slim image was not selected'

printf 'version=android15-6.6\nmode=golinux\nsource=github\nslim=true\n' > "$DDK_PROJ_CFG"
load_proj_cfg
assert_eq "$DDK_VER" android15-6.6
assert_eq "$DROID_DDK_MODE" golinux
assert_eq "$SOURCE" github
assert_eq "$DROID_DDK_SLIM" true

cat > "$TEST_DIR/bin/dddk-golinux" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$DDDK_GL_LOG"
EOF
chmod 0755 "$TEST_DIR/bin/dddk-golinux"
mkdir -p "$TEST_DIR/mod"
(
	cd "$TEST_DIR/project"
	DDDK_GL_LOG="$TEST_DIR/gl.log" \
		DDDK_GOLINUX_BIN="$TEST_DIR/bin/dddk-golinux" \
		DDDK_CACHE_DIR="$TEST_DIR/cache" \
		HOME="$HOME" \
		"$ROOT/scripts/dddk" build --module "$TEST_DIR/mod" -- -j2 > "$TEST_DIR/gl-build.stdout"
)
grep -Fq 'Building in golinux (zero-Docker): ghcr.io/feicong/droid-ddk-min:android15-6.6' "$TEST_DIR/gl-build.stdout" || \
	fail 'golinux build banner missing'
grep -Fq -- '--image ghcr.io/feicong/droid-ddk-min:android15-6.6' "$TEST_DIR/gl.log" || \
	fail 'golinux exec did not receive slim image'
grep -Fq -- 'make -C /kernel/src O=/kernel/out M=/build modules -j2' "$TEST_DIR/gl.log" || \
	fail 'golinux exec did not pass kbuild command'

mkdir -p "$TEST_DIR/fresh"
(
	cd "$TEST_DIR/fresh"
	DDDK_GL_LOG="$TEST_DIR/gl-doc.log" \
		DDDK_GOLINUX_BIN="$TEST_DIR/bin/dddk-golinux" \
		DDDK_CACHE_DIR="$TEST_DIR/cache" \
		HOME="$HOME" \
		"$ROOT/scripts/dddk" doctor < /dev/null > "$TEST_DIR/gl-doc.stdout"
)
[[ ! -e "$TEST_DIR/fresh/.dddk-config" ]] || fail 'doctor created unexpected .dddk-config'
grep -Fq -- 'doctor --cache-dir' "$TEST_DIR/gl-doc.log" || \
	fail 'golinux doctor was not invoked'
