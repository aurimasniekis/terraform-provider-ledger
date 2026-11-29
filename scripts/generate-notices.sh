#!/bin/sh
# Writes THIRD_PARTY_NOTICES.txt: the licence texts of every Go module compiled into the provider binary, plus the
# licence and patent grant of the Go standard library and runtime (ADR-0001 section 9, ADR-0003). GoReleaser runs it
# as a before hook and ships the file in every archive.
#
#   scripts/generate-notices.sh [OUTPUT]     (default: THIRD_PARTY_NOTICES.txt in the working directory)
#   scripts/generate-notices.sh --targets    (print the TARGETS below, one goos/goarch per line, and exit)
#
# It fails when a module has no directory or no licence file, or when the Go distribution has no LICENSE, so an
# incomplete notices file is never written. A module's NOTICE files (NOTICE, NOTICE.txt or NOTICE.md) are included
# after its licence file, because some licences require them to be passed on. Any other NOTICE* file in a module is
# left out with a warning on stderr: its licence terms may still have to be passed on.
set -eu

OUT=${1:-THIRD_PARTY_NOTICES.txt}
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

# The module list is the union over every GoReleaser target (goos/goarch matrix and ignore rules in .goreleaser.yml),
# not just the host platform, so a dependency that only some targets compile in is still listed. Today the lists are
# identical for every target. Keep this list in step with .goreleaser.yml: make release-targets-check fails when the two
# differ. darwin/386, darwin/arm and windows/arm are not Go targets in the toolchain go.mod pins (go tool dist list), so
# this list omits them and .goreleaser.yml excludes them.
TARGETS="freebsd/386 freebsd/amd64 freebsd/arm freebsd/arm64 \
linux/386 linux/amd64 linux/arm linux/arm64 \
darwin/amd64 darwin/arm64 \
windows/386 windows/amd64 windows/arm64"

if [ "${1:-}" = "--targets" ]; then
  for target in $TARGETS; do
    echo "$target"
  done
  exit 0
fi

# Modules in the main package's dependency graph: the ones linked into the binary (test-only modules are left out).
# CGO_ENABLED=0 matches the build (see the build target in .goreleaser.yml and the Makefile).
: > "$WORK/raw"
for target in $TARGETS; do
  GOOS=${target%/*} GOARCH=${target#*/} CGO_ENABLED=0 \
    go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . >> "$WORK/raw"
done
grep . "$WORK/raw" | LC_ALL=C sort -u > "$WORK/modules"

# No module may be replaced (a replace directive could point at a fork): MPL-2.0 modules are shipped unmodified, with a
# pointer to the upstream source only (docs/decisions/0001 section 9). A replaced module fails the build here.
replaced=$(go list -m -f '{{if .Replace}}{{.Path}} => {{.Replace.Path}}{{end}}' all | grep . || true)
if [ -n "$replaced" ]; then
  echo "go.mod has replace directives; the notices assume unmodified upstream modules:" >&2
  echo "$replaced" >&2
  exit 1
fi

# licence_id FILE: the SPDX identifier of a licence text, recognised from its wording. Fails on an unrecognised text, so
# a new licence is reviewed by a person instead of being summarised wrongly. The full text is always reproduced.
licence_id() {
  if grep -Eq 'Mozilla Public License,? [Vv]ersion 2\.0' "$1"; then echo MPL-2.0
  elif grep -q 'Apache License' "$1" && grep -q 'Version 2.0, January 2004' "$1"; then echo Apache-2.0
  elif grep -q 'Permission is hereby granted, free of charge' "$1"; then echo MIT
  elif grep -q 'Permission to use, copy, modify, and/or distribute this software' "$1"; then echo ISC
  elif grep -q 'Redistribution and use in source and binary forms' "$1"; then
    if grep -q 'Neither the name' "$1"; then echo BSD-3-Clause; else echo BSD-2-Clause; fi
  else echo UNKNOWN
  fi
}

# module_licence_file DIR: the licence file of a module directory (first LICENSE*/COPYING* by name).
module_licence_file() {
  find "$1" -maxdepth 1 -type f \( -iname 'LICEN[CS]E*' -o -iname 'COPYING*' \) | LC_ALL=C sort | head -n 1
}

: > "$WORK/index"
while read -r path version dir; do
  [ -n "$dir" ] || { echo "module $path $version has no directory in the module cache; run go mod download" >&2; exit 1; }
  lic=$(module_licence_file "$dir")
  [ -n "$lic" ] || { echo "module $path $version has no licence file in $dir" >&2; exit 1; }
  id=$(licence_id "$lic")
  if [ "$id" = UNKNOWN ]; then
    echo "module $path $version: licence file $(basename "$lic") is not a recognised licence text; extend licence_id after reading it" >&2
    exit 1
  fi
  echo "$path@$version $id" >> "$WORK/index"
done < "$WORK/modules"

GOVERSION=$(go env GOVERSION)
GOROOT_DIR=$(go env GOROOT)
if [ -z "$GOVERSION" ] || [ ! -f "$GOROOT_DIR/LICENSE" ]; then
  echo "the Go distribution at '$GOROOT_DIR' has no LICENSE (or go env GOVERSION is empty)" >&2
  exit 1
fi

# section TITLE FILE: a titled block holding the file, unmodified.
section() {
  echo "================================================================================"
  echo "$1"
  echo "================================================================================"
  cat "$2"
  echo
}

{
  echo "Third-party notices for terraform-provider-ledger"
  echo
  echo "The provider itself is licensed under the Apache License 2.0 (LICENSE). The Go standard library and runtime"
  echo "($GOVERSION) are compiled into the provider binary as well; their licence (LICENSE) and patent grant (PATENTS)"
  echo "from the Go distribution are reproduced first. The Go modules listed below are compiled into the provider binary"
  echo "too; each is reproduced here with its licence text, and with its NOTICE files where it has them, unmodified."
  echo "Modules under the Mozilla Public License 2.0 (MPL-2.0) are included as required by ADR-0001 section 9. The source"
  echo "code of each module at the listed version is available from the Go module proxy (https://proxy.golang.org) and"
  echo "from the module's repository."
  echo
  section "Go standard library and runtime ($GOVERSION): LICENSE" "$GOROOT_DIR/LICENSE"
  if [ -f "$GOROOT_DIR/PATENTS" ]; then
    section "Go standard library and runtime ($GOVERSION): PATENTS" "$GOROOT_DIR/PATENTS"
  else
    echo "the Go distribution at '$GOROOT_DIR' has no PATENTS file" >&2
    exit 1
  fi

  echo "Modules compiled into the provider binary (module@version, licence):"
  echo
  sed 's/^/  /' "$WORK/index"
  echo

  while read -r path version dir; do
    lic=$(module_licence_file "$dir")
    section "$path $version ($(basename "$lic"))" "$lic"
    if [ "$(licence_id "$lic")" = MPL-2.0 ]; then
      echo "Source Code Form of $path $version (MPL-2.0 section 3.2): unmodified upstream source, available from"
      echo "https://proxy.golang.org/$path/@v/$version.zip and from the module's repository."
      echo
    fi

    find "$dir" -maxdepth 1 -type f \( -iname NOTICE -o -iname NOTICE.txt -o -iname NOTICE.md \) | LC_ALL=C sort > "$WORK/notice-files"
    find "$dir" -maxdepth 1 -type f -iname 'NOTICE*' | LC_ALL=C sort > "$WORK/notice-all"
    comm -23 "$WORK/notice-all" "$WORK/notice-files" | while read -r skipped; do
      echo "warning: $path $version: skipped $(basename "$skipped"), which is not NOTICE, NOTICE.txt or NOTICE.md; check whether its licence terms must be passed on" >&2
    done
    while read -r notice; do
      section "$path $version ($(basename "$notice"))" "$notice"
    done < "$WORK/notice-files"
  done < "$WORK/modules"
} > "$WORK/notices"

mv "$WORK/notices" "$OUT"
echo "wrote $OUT ($GOVERSION runtime and $(wc -l < "$WORK/modules" | tr -d ' ') modules)"
