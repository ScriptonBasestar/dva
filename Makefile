BINARY     := dva
MODULE     := github.com/ScriptonBasestar/dva
BUILD_DIR  := ./bin
BUILD_FLAGS := -trimpath

# Both destinations remain configurable for an isolated install fixture. A local build installs
# once into the CE own-build directory (devenv own-cli-install), so it never leaves a second copy
# in ~/.local/bin or the Go bin directory; release installs keep their own paths. Callers may set
# LOCAL_BIN_DIR and GO_BIN_DIR without changing their real HOME or Go toolchain configuration.
# An explicitly empty GO_BIN_DIR falls back to GOBIN or the first GOPATH entry; that resolution
# is delayed until the installer runs because `make help` must not need a working Go command.
LOCAL_BIN_DIR ?= $(HOME)/.local/share/ce/bin
GO_BIN_DIR ?= $(LOCAL_BIN_DIR)

# Workflow source directories (single source of truth)
WF_LIBRARY  := agent-mesh-flows/shared/library

# Generated flow and embeddable library files (output of make generate)
# library_reference.txt: DVA CLI library output and corpus for removed_keys_test
# dva_guide_template.txt: embedded by ai_docs.go (static, hand-authored)
GEN_DIR         := internal/cli
GEN_LIBRARY     := $(GEN_DIR)/library_reference.txt
WF_PUBLIC_FLOWS := agent-mesh-flows/dva-diagnose.yaml \
	agent-mesh-flows/dva-discover.yaml \
	agent-mesh-flows/dva-improve.yaml \
	agent-mesh-flows/dva-improve-guided.yaml \
	agent-mesh-flows/dva-improve-guided/00-analyze.yaml \
	agent-mesh-flows/dva-improve-guided/30-configure.yaml

.PHONY: install-hooks build install install-binary test test-integration test-skill-dogfood test-skill-dogfood-prebuilt lint clean fmt fmt-check vet help generate check-generate doc-check commit-check release-check release-preflight release-clean release-postflight dogfood-skill-install

## build: Build the dva binary (CI)
build: generate
	$(eval VERSION := $(shell grep -E '^[[:space:]]+Version = ' internal/config/version.go | cut -d'"' -f2))
	$(eval COMMIT  := $(shell git rev-parse HEAD 2>/dev/null || echo "none"))
	# Use the source timestamp so reinstalling the same revision preserves the CI engine identity.
	$(eval BUILD_DATE := $(shell TZ=UTC git --no-replace-objects -c log.showSignature=false log -1 --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd $(COMMIT) 2>/dev/null || echo unknown))
	go build $(BUILD_FLAGS) -ldflags '-s -w -X $(MODULE)/internal/config.Version=$(VERSION) -X $(MODULE)/internal/config.Commit=$(COMMIT) -X $(MODULE)/internal/config.BuildDate=$(BUILD_DATE)' -o $(BUILD_DIR)/$(BINARY) ./cmd/dva

## build-ci-executor: Build the optional stdio queue adapter without installing it
.PHONY: build-ci-executor
build-ci-executor:
	go build $(BUILD_FLAGS) -ldflags "-X main.revision=$(shell git rev-parse HEAD)" -o $(BUILD_DIR)/dva-ci-executor ./cmd/dva-ci-executor

## install-ci-executor: Install the optional executable only, without a target binding
.PHONY: install-ci-executor
install-ci-executor: build-ci-executor
	@$(MAKE) --no-print-directory install-binary BINARY=dva-ci-executor INSTALL_SOURCE="$(abspath $(BUILD_DIR)/dva-ci-executor)"

# Optional offline conformance only. No release, install or cluster access.
.PHONY: check-component-delivery
check-component-delivery:
	@set -eu; \
	: "$${ENGINEERING_DEFINER:?set trusted engineering checkout}" "$${DEPLOYMENT_DEFINER:?set trusted delivery checkout}" "$${DELIVERY_RECORD:?set component delivery JSON}"; \
	pin=5f078d0e044303096c15700eed018ab9acaf11db; \
	launcher="$$DEPLOYMENT_DEFINER/scripts/consumer.py"; \
	expected=$$(git --no-replace-objects -C "$$DEPLOYMENT_DEFINER" rev-parse --verify "$$pin:scripts/consumer.py"); \
	actual=$$(git hash-object --no-filters "$$launcher"); \
	[ "$$actual" = "$$expected" ] || { echo "Unpinned deployment launcher" >&2; exit 1; }; \
	uv run --offline --no-project python -I "$$launcher" "$$pin" --product dva --component dva --language go --record "$$DELIVERY_RECORD"

## install: Atomically replace each dva destination with a verified binary
install: build
	@$(MAKE) --no-print-directory install-binary INSTALL_SOURCE="$(abspath $(BUILD_DIR)/$(BINARY))"

# install-binary deliberately has no build/generate prerequisites. `install` is the public
# entrypoint; this narrow target lets tests exercise only installation against a disposable,
# prebuilt executable without writing generated source files in the checkout.
install-binary:
	@set -eu; \
		replacement_ledger='none'; \
		rollback_ledger='none'; rollback_failed=0; \
		fail() { \
			printf '%s\n' "make install: ERROR: $$*" >&2; \
			if [ "$$replacement_ledger" = none ]; then printf '%s\n' "make install: replacement ledger: none; no destination was updated" >&2; \
			else printf '%s\n' "make install: completed replacement ledger: $$replacement_ledger" >&2; fi; \
			if [ "$$rollback_ledger" != none ]; then printf '%s\n' "make install: rollback ledger: $$rollback_ledger" >&2; fi; \
			exit 1; \
		}; \
		resolve_dir() { \
			mkdir -p "$$1" || fail "cannot create destination directory $$1"; \
			(cd "$$1" && pwd -P) || fail "cannot resolve destination directory $$1"; \
		}; \
		resolve_go_bin_dir() { \
			if [ -n "$(GO_BIN_DIR)" ]; then printf '%s\n' "$(GO_BIN_DIR)"; \
			elif [ -n "$${GOBIN:-}" ]; then printf '%s\n' "$$GOBIN"; \
			else \
				configured_gobin=$$(go env GOBIN) || fail "cannot resolve Go bin directory with go env GOBIN"; \
				if [ -n "$$configured_gobin" ]; then printf '%s\n' "$$configured_gobin"; \
				else \
					configured_gopath=$$(go env GOPATH) || fail "cannot resolve Go bin directory with go env GOPATH"; \
					first_gopath=$${configured_gopath%%:*}; \
					[ -n "$$first_gopath" ] || fail "go env GOPATH returned an empty first path"; \
					printf '%s/bin\n' "$$first_gopath"; \
				fi; \
			fi; \
		}; \
		source="$(INSTALL_SOURCE)"; \
		[ -n "$$source" ] || fail "set INSTALL_SOURCE to the prebuilt dva executable"; \
		[ -f "$$source" ] || fail "built binary is missing: $$source"; \
		[ -x "$$source" ] || fail "built binary is not executable: $$source"; \
		local_dir=$$(resolve_dir "$(LOCAL_BIN_DIR)"); \
		requested_go_dir=$$(resolve_go_bin_dir); \
		go_dir=$$(resolve_dir "$$requested_go_dir"); \
		exec python3 -I tools/installcheck/install_lock.py "$$local_dir" "$$go_dir" "$$source" "$(BINARY)"

## dogfood-skill-install: Black-box test a selected SHA-pinned DVA executable against a stable flow repository
dogfood-skill-install:
	@test -n "$(DVA_BIN)" || { echo "ERROR: set DVA_BIN to the absolute path of the selected dva executable" >&2; exit 2; }
	@test -n "$(DVA_SHA256)" || { echo "ERROR: set DVA_SHA256 to the independently recorded SHA-256 of DVA_BIN" >&2; exit 2; }
	@test -n "$(FLOW_ROOT)" || { echo "ERROR: set FLOW_ROOT to an absolute flow Git repository root whose state will remain stable" >&2; exit 2; }
	go run ./tools/skilldogfood --dva-bin "$(DVA_BIN)" --expected-sha256 "$(DVA_SHA256)" --flow-root "$(FLOW_ROOT)"

go_test_fresh = $(if $(filter 1,$(DVA_CI_FRESH)),-count=1)
# Hosted CI sets UNIT_TEST_SHARD in the environment to run one shard of this same
# suite. Unexported, so tests that run make themselves still see the whole suite.
unexport UNIT_TEST_SHARD
unit_test_select = $(if $(UNIT_TEST_SHARD),packages=$$(sh scripts/ci-unit-shard.sh $(UNIT_TEST_SHARD)) || exit 1;)
unit_test_packages = $(if $(UNIT_TEST_SHARD),$$packages,./...)
unit_test_args = $(go_test_fresh) -timeout 5m -race -cover $(GOTESTFLAGS) $(unit_test_packages)
integration_test_args = $(go_test_fresh) -tags=integration -race -timeout 10m $(GOTESTFLAGS) ./internal/integration/...
DVA_DOGFOOD_BIN ?= $(abspath $(BUILD_DIR)/$(BINARY))

## test: Run all tests (CI)
# Two GitHub Actions constraints live outside this recipe:
# 1. Do not close stdin here. The runner multiplexes the step over fd 0;
#    `exec </dev/null` produced a silent 30–45m lost-communication abort.
#    Tests that must not inherit stdin are gated in ExecSubprocess via
#    testing.Testing().
# 2. The CI Test / Integration Test steps set GOMAXPROCS=1 so -race cannot
#    saturate a 2-core hosted runner and starve its heartbeat.
test:
	@$(unit_test_select) if [ "$${DVA_PROJECT_CI_RAW_JSON:-}" = 1 ]; then \
		go test $(unit_test_args); \
	else \
		go run ./tools/cimetrics run --check unit -- go test -json $(unit_test_args); \
	fi

## test-skill-dogfood: Build and run the skill-installer round-trip independently
test-skill-dogfood: build
	$(MAKE) test-skill-dogfood-prebuilt DVA_DOGFOOD_BIN="$(abspath $(BUILD_DIR)/$(BINARY))"

## test-skill-dogfood-prebuilt: Run the skill-installer round-trip with the binary already built (CI)
test-skill-dogfood-prebuilt:
	@test -x "$(DVA_DOGFOOD_BIN)" || { echo "ERROR: executable missing: $(DVA_DOGFOOD_BIN)" >&2; exit 1; }
	DVA_DOGFOOD_BIN="$(DVA_DOGFOOD_BIN)" go run ./tools/cimetrics run --check skill-dogfood -- go test -json $(go_test_fresh) -run '^TestBuiltExecutableDogfood$$' ./tools/skilldogfood

## test-integration: Run integration tests (requires build tag) (CI)
test-integration:
	@if [ "$${DVA_PROJECT_CI_RAW_JSON:-}" = 1 ]; then \
		go test $(integration_test_args); \
	else \
		go run ./tools/cimetrics run --check integration -- go test -json $(integration_test_args); \
	fi

## lint: Run linters (golangci-lint v2 + gopls check, both pinned in .mise.toml)
lint: vet fmt-check
	go run ./tools/archcheck
	go run ./tools/cimetrics run --check lint-preflight -- sh scripts/ci-lint.sh preflight
	go run ./tools/cimetrics run --check lint-golangci -- sh scripts/ci-lint.sh golangci
	go run ./tools/cimetrics run --check lint-gopls -- sh scripts/ci-lint.sh gopls

## vet: Run go vet
vet:
	go vet ./...

## fmt: Format code
fmt:
	gofmt -w -s .

## fmt-check: Verify every Go file satisfies gofmt -s (CI)
fmt-check:
	@total=$$(find . -path ./tmp -prune -o -name '*.go' -print | wc -l | tr -d ' '); \
	if [ "$$total" -eq 0 ]; then \
		echo "ERROR: fmt-check found no .go files — it would have passed vacuously"; exit 1; \
	fi; \
	bad=$$(gofmt -s -l .); \
	if [ -n "$$bad" ]; then \
		echo "ERROR: not gofmt -s formatted — run 'make fmt' and commit:"; \
		printf '%s\n' "$$bad" | sed 's/^/  /'; \
		exit 1; \
	fi; \
	echo "gofmt -s: $$total files checked, 0 unformatted"

## clean: Remove build artifacts
clean:
	rm -rf $(BUILD_DIR)
	go clean -cache
	@# go clean -cache clears GOCACHE only. Once lint has its own cache (see the lint
	@# target), that cache has no other route out through make, and per-checkout scoping
	@# does not remove the need: deleting a source file inside one checkout strands its
	@# cached findings by the same mechanism, just less often. TASK-203.
	rm -rf $(CURDIR)/tmp/golangci-lint-cache

# Go caches the linked executable for go run. Run each validator every time
# so Git history, generated files and the working tree are always rechecked.
run_check_tool := go run -buildvcs=false -ldflags="-s -w"

## generate: Generate DVA library references and self-contained Agent Mesh flows
generate:
	@echo "Regenerating Go-sourced fact blocks in shared-guardrails.md..."
	@$(run_check_tool) ./tools/libgen
	@echo "Generating embeddable files from $(WF_LIBRARY)/..."
	@set -e; { echo "# DO NOT EDIT — generated by 'make generate' from $(WF_LIBRARY)/"; \
	   echo ""; \
	   cat $(WF_LIBRARY)/shared-guardrails.md; \
	   echo ""; \
	   cat $(WF_LIBRARY)/shared-checklist.md; \
	   echo ""; \
	   cat $(WF_LIBRARY)/dva-schema.md; \
	   echo ""; \
	   cat $(WF_LIBRARY)/naming-presets.md; \
	   echo ""; \
	   cat $(WF_LIBRARY)/reference-examples.md; \
	} > $(GEN_LIBRARY)
	@echo "Generated: $(GEN_LIBRARY)"
	@# Run after libgen and library assembly so generators see the updated inputs.
	@$(run_check_tool) ./tools/internal/genbatch

## check-generate: Verify generated files are up-to-date
check-generate:
	@set -e; \
		before=$$(git diff --binary --no-ext-diff -- $(GEN_LIBRARY) $(WF_LIBRARY)/shared-guardrails.md $(WF_PUBLIC_FLOWS) AGENTS.md .agents/skills claude-plugin/skills docs/agent-deny-rules.md | git hash-object --stdin); \
		$(MAKE) generate; \
		after=$$(git diff --binary --no-ext-diff -- $(GEN_LIBRARY) $(WF_LIBRARY)/shared-guardrails.md $(WF_PUBLIC_FLOWS) AGENTS.md .agents/skills claude-plugin/skills docs/agent-deny-rules.md | git hash-object --stdin); \
		[ "$$before" = "$$after" ] || { echo "ERROR: generated files are stale — run 'make generate' and commit"; exit 1; }

## doc-check: Enforce doc size limits, markdown links, CI labels, flow decision gates, plan/task progress consistency (TASK-090), CHANGELOG drift and Makefile/dva.yml docs-gate parity (CI)
doc-check:
	@# Keep the standalone standard-library document scanner first.
	@echo "Running doccheck"
	@$(run_check_tool) ./tools/doccheck
	@$(run_check_tool) ./tools/internal/docchecks

## commit-check: Hold commit subjects since the gate's baseline to the format SSOT (CI)
commit-check:
	@# This was deliberately absent from ci.yml, because the check reads git history and CI
	@# clones are routinely shallow — there the pinned baseline is simply not present, the
	@# range would resolve to zero commits, and commitcheck exits 2 rather than reporting a
	@# clean run. That objection was about the clone, not the check: the ci.yml job that runs
	@# this target checks out with fetch-depth: 0, so the baseline is reachable and the range
	@# is real. Do not add it to a job that checks out shallowly.
	@#
	@# CI is the backstop, not the gate. It runs after a push, and this repository's branches
	@# integrate straight to master, so by the time CI speaks the subject is already published
	@# and unfixable. The gate that can still be acted on is the commit-msg hook — see
	@# install-hooks.
	go run ./tools/commitcheck

## install-hooks: Point this clone's git hooks at .githooks (subject gate; run once per clone)
install-hooks:
	@# Not automatic, because git will not let a repository install its own hooks — that is a
	@# code-execution boundary, and it is the reason this cannot be guaranteed by checkout
	@# alone. One command per clone; worktrees created from it inherit the setting.
	git config core.hooksPath .githooks
	@echo "hooks: core.hooksPath = .githooks (commit-msg enforces the subject format SSOT)"

## release-check: Build and verify GoReleaser snapshot archives and checksums (CI)
release-check: build
	@set -eu; \
		tag=$$(git describe --tags --exact-match 2>/dev/null || true); \
		commit=$$(git rev-parse HEAD); \
		short_commit=$$(git show --format=%h HEAD --quiet); \
		version=$$(grep -E '^[[:space:]]+Version = ' internal/config/version.go | cut -d'"' -f2); \
		snapshot_version=$$(go run ./tools/releasecheck snapshot-version --tag "$$tag" --commit "$$commit" --short-commit "$$short_commit"); \
		go run ./tools/releasecheck stamping; \
		go run ./tools/releasecheck version --tag "$$tag"; \
		go run ./tools/releasecheck binary --binary ./bin/dva --commit "$$commit" --version "$$version"; \
		DVA_SNAPSHOT_VERSION="$$snapshot_version" goreleaser release --snapshot --clean; \
		go run ./tools/releasecheck artifacts --dist dist; \
		host_os=$$(go env GOOS); host_arch=$$(go env GOARCH); \
		archive="dist/dva_$${host_os}_$${host_arch}.tar.gz"; \
		tmp_dir=$$(mktemp -d); trap 'rm -rf "$$tmp_dir"' EXIT; \
		tar -xzf "$$archive" -C "$$tmp_dir"; \
		go run ./tools/releasecheck binary --binary "$$tmp_dir/dva" --commit "$$commit" --version "$$snapshot_version" --snapshot

## release-preflight: Validate a clean detached release worktree and its non-persisting GitHub publication prerequisites
release-preflight:
	@test -n "$(RELEASE_TAG)" || { echo "ERROR: set RELEASE_TAG (for example v0.1.47)" >&2; exit 2; }
	@test -n "$(RELEASE_COMMIT)" || { echo "ERROR: set RELEASE_COMMIT to the full immutable commit SHA" >&2; exit 2; }
	@test -n "$(RELEASE_NOTES)" || { echo "ERROR: set RELEASE_NOTES to the reviewed release notes path" >&2; exit 2; }
	@test -n "$(RELEASE_NOTES_SHA256)" || { echo "ERROR: set RELEASE_NOTES_SHA256 to its recorded SHA-256" >&2; exit 2; }
	@go run ./tools/releaseworkflow preflight --tag "$(RELEASE_TAG)" --commit "$(RELEASE_COMMIT)" --release-notes "$(RELEASE_NOTES)" --release-notes-sha256 "$(RELEASE_NOTES_SHA256)" --cleanup-path dist --cleanup-path bin --cleanup-path tmp

## release-postflight: Verify the final published release identity, exact assets, and local cleanup after manual publication
release-postflight:
	@test -n "$(RELEASE_TAG)" || { echo "ERROR: set RELEASE_TAG (for example v0.1.47)" >&2; exit 2; }
	@test -n "$(RELEASE_COMMIT)" || { echo "ERROR: set RELEASE_COMMIT to the full immutable commit SHA" >&2; exit 2; }
	@go run ./tools/releaseworkflow postflight --tag "$(RELEASE_TAG)" --commit "$(RELEASE_COMMIT)" --cleanup-path dist --cleanup-path bin --cleanup-path tmp

## release-clean: Remove only the local release workflow outputs before postflight verification
release-clean:
	@go run ./tools/releaseworkflow clean

## help: Show this help
help:
	@echo "Available targets:"
	@grep -E '^##' $(MAKEFILE_LIST) | sed 's/## /  /' | column -t -s ':'

# Compatibility aliases for callers of the supervised profiles. Native Make
# targets shared by recovery, hosted CI and DVA never call these aliases.
DVA ?= dva
.PHONY: ci ci-core ci-full
## ci: Compatibility alias for `dva ci commit`
ci:
	$(DVA) ci commit

## ci-core: Compatibility alias for `dva ci core`
ci-core:
	$(DVA) ci core

## ci-full: Compatibility alias for `dva ci full`
ci-full:
	$(DVA) ci full

.PHONY: recovery-check
## recovery-check: Verify native build and core gates with an unusable installed DVA
recovery-check:
	sh scripts/without-dva.sh $(MAKE) --no-print-directory --no-keep-going -j1 build test lint doc-check

.PHONY: prepare-macos-platform ci-macos

## prepare-macos-platform: Prepare isolated verified tools for explicit local macOS checks
prepare-macos-platform:
	bash scripts/local-macos-platform.sh prepare

## ci-macos: Compatibility alias for `dva ci macos-platform`
ci-macos:
	$(DVA) ci macos-platform
