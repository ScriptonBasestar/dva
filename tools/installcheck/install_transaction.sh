#!/bin/sh
# Called by install_lock.py with the destination locks held.
set -eu
local_dir=$1
go_dir=$2
source=$3
binary=$4
replacement_ledger='none';
rollback_ledger='none'; rollback_failed=0;
fail() {
	printf '%s\n' "make install: ERROR: $*" >&2;
	if [ "$replacement_ledger" = none ]; then printf '%s\n' "make install: replacement ledger: none; no destination was updated" >&2;
	else printf '%s\n' "make install: completed replacement ledger: $replacement_ledger" >&2; fi;
	if [ "$rollback_ledger" != none ]; then printf '%s\n' "make install: rollback ledger: $rollback_ledger" >&2; fi;
	exit 1;
};
sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		hash_output=$(sha256sum "$1") || return $?; digest=${hash_output%% *};
	elif command -v shasum >/dev/null 2>&1; then
		hash_output=$(shasum -a 256 "$1") || return $?; digest=${hash_output%% *};
	elif command -v openssl >/dev/null 2>&1; then
		hash_output=$(openssl dgst -sha256 "$1") || return $?; digest=${hash_output##* };
	else return 127; fi;
	[ ${#digest} -eq 64 ] || return 1;
	case "$digest" in *[!0123456789abcdef]*) return 1;; esac;
	printf '%s\n' "$digest";
};
preflight_target() {
	target="$1"; label="$2";
	if [ -d "$target" ]; then fail "refusing $label destination directory: $target"; fi;
	if [ -L "$target" ]; then fail "refusing $label destination symbolic link: $target"; fi;
	if [ -e "$target" ] && [ ! -f "$target" ]; then fail "refusing non-regular $label destination: $target"; fi;
};
local_target="$local_dir/$binary";
go_target="$go_dir/$binary";
preflight_target "$local_target" local;
preflight_target "$go_target" Go;
source_sha=$(sha256 "$source") || fail "cannot hash built binary $source";
source_version=$("$source" version) || fail "built binary does not report its version";
stage_local=''; stage_go=''; backup_local=''; backup_go='';
preserve_backup_local=no; preserve_backup_go=no;
local_existed=no; go_existed=no; local_replaced=no; go_replaced=no;
cleanup() {
	[ -z "$stage_local" ] || rm -f "$stage_local";
	[ -z "$stage_go" ] || rm -f "$stage_go";
	if [ "$preserve_backup_local" = no ]; then [ -z "$backup_local" ] || rm -f "$backup_local"; fi;
	if [ "$preserve_backup_go" = no ]; then [ -z "$backup_go" ] || rm -f "$backup_go"; fi;
};
trap cleanup EXIT HUP INT TERM;
stage_candidate() {
	stage_dir="$1"; stage_slot="$2";
	stage_file=$(mktemp "$stage_dir/.dva-install.XXXXXX") || fail "cannot stage candidate in $stage_dir";
	case "$stage_slot" in local) stage_local="$stage_file";; go) stage_go="$stage_file";; *) fail "unknown staging ledger slot $stage_slot";; esac;
	cp "$source" "$stage_file" || fail "cannot copy candidate into $stage_dir";
	chmod 755 "$stage_file" || fail "cannot make staged candidate executable in $stage_dir";
	[ -x "$stage_file" ] || fail "staged candidate is not executable in $stage_dir";
	candidate_sha=$(sha256 "$stage_file") || fail "cannot hash staged candidate in $stage_dir";
	[ "$candidate_sha" = "$source_sha" ] || fail "staged candidate SHA-256 differs in $stage_dir";
	candidate_version=$("$stage_file" version) || fail "staged candidate does not report its version in $stage_dir";
	[ "$candidate_version" = "$source_version" ] || fail "staged candidate version differs in $stage_dir";
	printf '%s\n' "make install: staged and verified $stage_file" >&2;
};
stage_candidate "$local_dir" local;
if [ "$go_target" = "$local_target" ]; then
	printf '%s\n' "make install: local and Go destinations are the same path; installing once" >&2;
else
	stage_candidate "$go_dir" go;
fi;
snapshot_target() {
	target="$1"; target_dir="$2"; target_slot="$3";
	if [ -e "$target" ]; then
		backup_file=$(mktemp "$target_dir/.dva-install-backup.XXXXXX") || fail "cannot stage rollback backup in $target_dir";
		case "$target_slot" in local) backup_local="$backup_file"; local_existed=yes;; go) backup_go="$backup_file"; go_existed=yes;; *) fail "unknown rollback ledger slot $target_slot";; esac;
		cp -p "$target" "$backup_file" || fail "cannot snapshot existing $target_slot destination $target";
		cmp -s "$target" "$backup_file" || fail "rollback backup bytes differ for $target_slot destination $target";
		printf '%s\n' "make install: snapshotted existing $target_slot destination for rollback" >&2;
	fi;
};
snapshot_target "$local_target" "$local_dir" local;
if [ -n "$stage_go" ]; then snapshot_target "$go_target" "$go_dir" go; fi;
append_ledger() {
	ledger_name="$1"; ledger_value="$2";
	case "$ledger_name" in
		replacement) if [ "$replacement_ledger" = none ]; then replacement_ledger="$ledger_value"; else replacement_ledger="$replacement_ledger, $ledger_value"; fi;;
		rollback) if [ "$rollback_ledger" = none ]; then rollback_ledger="$ledger_value"; else rollback_ledger="$rollback_ledger, $ledger_value"; fi;;
		*) fail "unknown ledger $ledger_name";;
	esac;
};
rollback_one() {
	backup_file="$1"; existed="$2"; target="$3"; label="$4";
	if [ "$existed" = yes ]; then
		if mv -f "$backup_file" "$target"; then
			case "$label" in local) backup_local='';; Go) backup_go='';; esac;
			append_ledger rollback "restored $label destination $target";
		else
			case "$label" in local) preserve_backup_local=yes;; Go) preserve_backup_go=yes;; esac;
			append_ledger rollback "recovery backup retained for $label destination: $backup_file";
			printf '%s\n' "make install: rollback failed: cannot restore $label destination $target; recovery backup retained at $backup_file" >&2; rollback_failed=1;
		fi;
	elif rm -f "$target"; then
		append_ledger rollback "removed newly created $label destination $target";
	else
		printf '%s\n' "make install: rollback failed: cannot remove newly created $label destination $target" >&2; rollback_failed=1;
	fi;
};
rollback_replacements() {
	if [ "$go_replaced" = yes ]; then rollback_one "$backup_go" "$go_existed" "$go_target" Go; fi;
	if [ "$local_replaced" = yes ]; then rollback_one "$backup_local" "$local_existed" "$local_target" local; fi;
};
rollback_and_fail() {
	failure_message="$1";
	rollback_replacements;
	if [ "$rollback_failed" -eq 0 ]; then fail "$failure_message; rollback succeeded";
	else fail "$failure_message; rollback failed"; fi;
};
replace_candidate() {
	stage_file="$1"; target="$2"; label="$3";
	failed_target="$target";
	if ! mv -f "$stage_file" "$target"; then
		rollback_and_fail "atomic replacement failed for $failed_target";
	fi;
	case "$label" in local) local_replaced=yes;; Go) go_replaced=yes;; *) fail "unknown replacement ledger slot $label";; esac;
	append_ledger replacement "$target";
};
replace_candidate "$stage_local" "$local_target" local; stage_local='';
if [ -n "$stage_go" ]; then replace_candidate "$stage_go" "$go_target" Go; stage_go=''; fi;
verify_target() {
	target="$1"; label="$2";
	failed_target="$target";
	[ -f "$target" ] || rollback_and_fail "$label destination is missing after replacement: $failed_target";
	[ -x "$target" ] || rollback_and_fail "$label destination is not executable after replacement: $failed_target";
	installed_sha=$(sha256 "$target") || rollback_and_fail "cannot hash $label destination after replacement: $failed_target";
	[ "$installed_sha" = "$source_sha" ] || rollback_and_fail "$label destination SHA-256 differs after replacement: $failed_target";
	installed_version=$("$target" version) || rollback_and_fail "$label destination does not report its version after replacement: $failed_target";
	[ "$installed_version" = "$source_version" ] || rollback_and_fail "$label destination version differs after replacement: $failed_target";
	printf 'make install: verified %s destination: %s (sha256=%s)\n' "$label" "$target" "$installed_sha";
};
verify_target "$local_target" local;
if [ "$go_target" != "$local_target" ]; then verify_target "$go_target" Go; fi;
printf '%s\n' "make install: installed version evidence:";
printf '%s\n' "$source_version";
warn_path_resolution() {
	destination_on_path=no; IFS=:; set -f;
	for path_dir in ${PATH:-}; do
		[ -n "$path_dir" ] && [ -d "$path_dir" ] || continue;
		resolved_dir=$(cd "$path_dir" 2>/dev/null && pwd -P) || continue;
		if [ "$resolved_dir" = "$local_dir" ] || [ "$resolved_dir" = "$go_dir" ]; then destination_on_path=yes; break; fi;
		shadow="$resolved_dir/$binary";
		[ -f "$shadow" ] && [ -x "$shadow" ] || continue;
		shadow_sha=$(sha256 "$shadow") || shadow_sha=unknown;
		[ "$shadow_sha" != "$source_sha" ] || continue;
		shadow_version=$("$shadow" version 2>/dev/null | head -n 1) || shadow_version='';
		printf '%s\n' "make install: WARNING: $shadow (${shadow_version:-unknown version}) comes before this install on PATH and shadows it; remove it or reorder PATH" >&2;
	done;
	if [ "$destination_on_path" = no ]; then
		if [ "$go_dir" = "$local_dir" ]; then path_dirs=$local_dir; else path_dirs="$local_dir, $go_dir"; fi;
		printf '%s\n' "make install: WARNING: no install destination is on PATH: $path_dirs" >&2;
	fi;
};
( warn_path_resolution ) </dev/null || :
