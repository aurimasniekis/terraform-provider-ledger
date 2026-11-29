#!/bin/sh
# Writes THIRD_PARTY_NOTICES.txt: the licence texts of every Go module compiled into the provider binary, plus the
# licence and patent grant of the Go standard library and runtime (ADR-0001 section 9, ADR-0003). GoReleaser runs it
# as a before hook and ships the file in every archive.
#
#   scripts/generate-notices.sh [OUTPUT]     (default: THIRD_PARTY_NOTICES.txt in the working directory)
#   scripts/generate-notices.sh --targets    (print the TARGETS below, one goos/goarch per line, and exit)
#   scripts/generate-notices.sh --self-test  (check the helpers against scripts/testdata/notices, and exit; run from the
#                                             repository root)
#
# It fails when a module has no directory or no licence file, when a licence text is not recognised, when a module of
# golang.org/x or google.golang.org/protobuf has no PATENTS file, or when the Go distribution has no LICENSE or PATENTS,
# so an incomplete notices file is never written. Every LICENSE* and COPYING* file of a module is reproduced, in name
# order, and none is stripped. A file that holds more than one licence text (a combined dual-licence file) is labelled
# with every text it holds, and the index says that it is combined. A module's PATENTS* files are reproduced after its
# licence files, then its NOTICE files (NOTICE, NOTICE.txt or NOTICE.md), because some licences require them to be
# passed on. Any other NOTICE* file in a module is left out with a warning on stderr: its licence terms may still have
# to be passed on.
set -eu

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

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

# licence_ids FILE: the SPDX identifiers of the licence texts in FILE, space-separated, recognised from their wording.
# A combined file can hold several texts and every one is listed. Prints nothing for a text not recognised here.
licence_ids() {
  ids=""
  if grep -Eq 'Mozilla Public License,? [Vv]ersion 2\.0' "$1"; then ids="$ids MPL-2.0"; fi
  if grep -q 'Apache License' "$1" && grep -q 'Version 2.0, January 2004' "$1"; then ids="$ids Apache-2.0"; fi
  if grep -q 'Permission is hereby granted, free of charge' "$1"; then ids="$ids MIT"; fi
  if grep -q 'Permission to use, copy, modify, and/or distribute this software' "$1"; then ids="$ids ISC"; fi
  if grep -q 'Redistribution and use in source and binary forms' "$1"; then
    if grep -q 'Neither the name' "$1"; then ids="$ids BSD-3-Clause"; else ids="$ids BSD-2-Clause"; fi
  fi
  echo "${ids# }"
}

# file_label FILE: the label of a licence file in the index: its SPDX identifier, or for a combined file every identifier
# it holds joined with "+", so that no one reads it as a single licence. Fails on a text not recognised: a new licence
# is reviewed by a person instead of being summarised wrongly.
file_label() {
  ids=$(licence_ids "$1")
  if [ -z "$ids" ]; then
    echo "licence file $(basename "$1") is not a recognised licence text; extend licence_ids after reading it" >&2
    return 1
  fi
  case "$ids" in
    *" "*) echo "$(echo "$ids" | sed 's/ / + /g') (combined file: every text it holds is reproduced)" ;;
    *) echo "$ids" ;;
  esac
}

# module_licence_files DIR: the LICENSE* and COPYING* files of a module directory, in name order, one per line.
module_licence_files() {
  find "$1" -maxdepth 1 -type f \( -iname 'LICEN[CS]E*' -o -iname 'COPYING*' \) | LC_ALL=C sort
}

# patents_required PATH: whether the module must ship a PATENTS file (the Go Authors' patent grant, as the standard
# library does). Other modules' PATENTS files are reproduced too, when they have one.
patents_required() {
  case "$1" in
    golang.org/x/* | google.golang.org/protobuf | google.golang.org/protobuf/*) return 0 ;;
    *) return 1 ;;
  esac
}

# proxy_escape S: S as the Go module proxy spells it in a URL: each upper-case letter becomes ! and its lower-case form.
proxy_escape() {
  printf '%s\n' "$1" | LC_ALL=C awk '{ out = ""; for (i = 1; i <= length($0); i++) { c = substr($0, i, 1); out = out (c ~ /[A-Z]/ ? "!" tolower(c) : c) } print out }'
}

# index_line PATH VERSION DIR: the index line of a module, "  PATH@VERSION  FILE: LABEL; FILE: LABEL", for its licence files.
index_line() {
  module_licence_files "$3" > "$WORK/lics"
  [ -s "$WORK/lics" ] || { echo "module $1 $2 has no licence file in $3" >&2; return 1; }
  out=""
  while read -r lic; do
    label=$(file_label "$lic") || return 1
    out="${out:+$out; }$(basename "$lic"): $label"
  done < "$WORK/lics"
  echo "  $1@$2  $out"
}

# section TITLE FILE: a titled block holding the file, unmodified.
section() {
  echo "================================================================================"
  echo "$1"
  echo "================================================================================"
  cat "$2"
  echo
}

# module_section PATH VERSION DIR: the licence files (with the source pointer for MPL-2.0), the PATENTS files and the
# NOTICE files of a module, each reproduced unmodified.
module_section() {
  path=$1 version=$2 dir=$3
  module_licence_files "$dir" > "$WORK/lics"
  mpl=no
  while read -r lic; do
    section "$path $version ($(basename "$lic"))" "$lic"
    if licence_ids "$lic" | grep -qw MPL-2.0; then mpl=yes; fi
  done < "$WORK/lics"
  if [ "$mpl" = yes ]; then
    echo "Source Code Form of $path $version (MPL-2.0 section 3.2): unmodified upstream source, available from"
    echo "https://proxy.golang.org/$(proxy_escape "$path")/@v/$(proxy_escape "$version").zip and from the module's repository."
    echo
  fi

  find "$dir" -maxdepth 1 -type f -iname 'PATENTS*' | LC_ALL=C sort > "$WORK/patents"
  if [ ! -s "$WORK/patents" ] && patents_required "$path"; then
    echo "module $path $version has no PATENTS file in $dir; golang.org/x and protobuf modules ship one" >&2
    exit 1
  fi
  while read -r p; do
    section "$path $version ($(basename "$p"))" "$p"
  done < "$WORK/patents"

  find "$dir" -maxdepth 1 -type f \( -iname NOTICE -o -iname NOTICE.txt -o -iname NOTICE.md \) | LC_ALL=C sort > "$WORK/notice-files"
  find "$dir" -maxdepth 1 -type f -iname 'NOTICE*' | LC_ALL=C sort > "$WORK/notice-all"
  comm -23 "$WORK/notice-all" "$WORK/notice-files" | while read -r skipped; do
    echo "warning: $path $version: skipped $(basename "$skipped"), which is not NOTICE, NOTICE.txt or NOTICE.md; check whether its licence terms must be passed on" >&2
  done
  while read -r notice; do
    section "$path $version ($(basename "$notice"))" "$notice"
  done < "$WORK/notice-files"
}

# self_test: the helpers against the fixtures in scripts/testdata/notices. Exits 1 on the first failing expectation.
self_test() {
  F=scripts/testdata/notices
  status=0
  expect() { # NAME GOT WANT
    if [ "$2" = "$3" ]; then echo "ok: $1"; else echo "::error::$1: got '$2', want '$3'" >&2; status=1; fi
  }
  expect "proxy_escape writes capital letters as ! and lower case" \
    "$(proxy_escape github.com/Azure/Go-Foo)" "github.com/!azure/!go-!foo"
  expect "a combined dual-licence file is labelled with both texts" \
    "$(file_label "$F/combined/LICENSE")" "Apache-2.0 + MIT (combined file: every text it holds is reproduced)"
  expect "a single-text file is labelled with its identifier" \
    "$(file_label "$F/dual-files/LICENSE-MIT")" "MIT"
  expect "two licence files of one module are each labelled and listed" \
    "$(index_line example.com/dual v1.0.0 "$F/dual-files")" "  example.com/dual@v1.0.0  LICENSE-APACHE: Apache-2.0; LICENSE-MIT: MIT"
  expect "the combined file is listed as combined" \
    "$(index_line example.com/combined v1.0.0 "$F/combined")" "  example.com/combined@v1.0.0  LICENSE: Apache-2.0 + MIT (combined file: every text it holds is reproduced)"
  if ( index_line example.com/unknown v1.0.0 "$F/unknown" ) > /dev/null 2>&1; then
    echo "::error::an unrecognised licence text was accepted" >&2; status=1
  else
    echo "ok: an unrecognised licence text is rejected"
  fi

  module_section example.com/Mixed v1.0.0 "$F/mpl" > "$WORK/mpl.out"
  if grep -qF 'https://proxy.golang.org/example.com/!mixed/@v/v1.0.0.zip' "$WORK/mpl.out" && grep -qF 'Mozilla Public License, version 2.0' "$WORK/mpl.out"; then
    echo "ok: an MPL-2.0 module gets its licence text and an escaped source pointer"
  else
    echo "::error::MPL-2.0 module: missing the licence text or the escaped source pointer" >&2; status=1
  fi

  module_section golang.org/x/fake v0.1.0 "$F/x-patents" > "$WORK/patents.out"
  if grep -qF 'Additional IP Rights Grant (Patents)' "$WORK/patents.out"; then
    echo "ok: a golang.org/x module reproduces its PATENTS file"
  else
    echo "::error::golang.org/x module: PATENTS file not reproduced" >&2; status=1
  fi
  if ( module_section golang.org/x/fake v0.1.0 "$F/x-no-patents" ) > /dev/null 2>&1; then
    echo "::error::a golang.org/x module without PATENTS was accepted" >&2; status=1
  else
    echo "ok: a golang.org/x module without a PATENTS file is rejected"
  fi
  return "$status"
}

main() {
  OUT=$1

  : > "$WORK/raw"
  for target in $TARGETS; do
    GOOS=${target%/*} GOARCH=${target#*/} CGO_ENABLED=0 \
      go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . >> "$WORK/raw"
  done
  grep . "$WORK/raw" | LC_ALL=C sort -u > "$WORK/modules"

  # No module may be replaced (a replace directive could point at a fork): MPL-2.0 modules are shipped unmodified, with
  # a pointer to the upstream source only (docs/decisions/0001 section 9). A replaced module fails the build here.
  replaced=$(go list -m -f '{{if .Replace}}{{.Path}} => {{.Replace.Path}}{{end}}' all | grep . || true)
  if [ -n "$replaced" ]; then
    echo "go.mod has replace directives; the notices assume unmodified upstream modules:" >&2
    echo "$replaced" >&2
    exit 1
  fi

  GOVERSION=$(go env GOVERSION)
  GOROOT_DIR=$(go env GOROOT)
  if [ -z "$GOVERSION" ] || [ ! -f "$GOROOT_DIR/LICENSE" ]; then
    echo "the Go distribution at '$GOROOT_DIR' has no LICENSE (or go env GOVERSION is empty)" >&2
    exit 1
  fi
  if [ ! -f "$GOROOT_DIR/PATENTS" ]; then
    echo "the Go distribution at '$GOROOT_DIR' has no PATENTS file" >&2
    exit 1
  fi

  # The index is built first, so a module that fails validation stops the run before anything is written.
  : > "$WORK/index"
  while read -r path version dir; do
    [ -n "$dir" ] || { echo "module $path $version has no directory in the module cache; run go mod download" >&2; exit 1; }
    index_line "$path" "$version" "$dir" >> "$WORK/index" || exit 1
  done < "$WORK/modules"

  {
    echo "Third-party notices for terraform-provider-ledger"
    echo
    echo "The provider itself is licensed under the Apache License 2.0 (LICENSE). The Go standard library and runtime"
    echo "($GOVERSION) are compiled into the provider binary as well; their licence (LICENSE) and patent grant (PATENTS)"
    echo "from the Go distribution are reproduced first. The Go modules listed below are compiled into the provider binary"
    echo "too; each is reproduced here with its licence text, unmodified, and with its PATENTS and NOTICE files where it has"
    echo "them. The patent grants of the golang.org/x and google.golang.org/protobuf modules are reproduced as for the"
    echo "standard library. A module with more than one licence file lists each file with its licence."
    echo "Modules under the Mozilla Public License 2.0 (MPL-2.0) are included as required by ADR-0001 section 9. The source"
    echo "code of each module at the listed version is available from the Go module proxy (https://proxy.golang.org) and"
    echo "from the module's repository."
    echo
    section "Go standard library and runtime ($GOVERSION): LICENSE" "$GOROOT_DIR/LICENSE"
    section "Go standard library and runtime ($GOVERSION): PATENTS" "$GOROOT_DIR/PATENTS"

    echo "Modules compiled into the provider binary (module@version, then each licence file with its licence):"
    echo
    cat "$WORK/index"
    echo

    while read -r path version dir; do
      module_section "$path" "$version" "$dir"
    done < "$WORK/modules"
  } > "$WORK/notices"

  mv "$WORK/notices" "$OUT"
  echo "wrote $OUT ($GOVERSION runtime and $(wc -l < "$WORK/modules" | tr -d ' ') modules)"
}

case "${1:-}" in
  --self-test) self_test; exit 0 ;;
  *) main "${1:-THIRD_PARTY_NOTICES.txt}" ;;
esac
