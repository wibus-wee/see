# See's common commands. Run `make` or `make help` to list them all.
#
# Dev mode is for looking at the app's UI by hand, a toast's look for
# instance: the Dev pane is in Settings, and a dev build shows it from the
# start; the Dev Mode switch in Advanced hides it. The pane only exists in a
# build made with the dev tag, so release builds, which `go tool mygo build`
# makes without it, do not have it.
#
# Install to this machine with `make install` or `make install-dev`.

# Where to install: an empty value means /Applications on macOS, falling
# back to ~/Applications when it cannot be written.
INSTALL_DIR ?=

.DEFAULT_GOAL := help
.PHONY: help dev run build build-dev see see-dev test test-dev vet verify fmt clean \
	ios ios-build install install-dev install-artifact

help: ## List these commands
	@grep -E '^[a-z-]+:.*?## ' $(MAKEFILE_LIST) | sed 's/:.*## /\t/' | expand -t 20

dev: ## Development app with live reload; Settings has the Dev pane
	GOFLAGS=-tags=dev go tool mygo dev

run: ## Live reload without the Dev pane
	go tool mygo dev

ios: ## Run on the booted iOS simulator
	go tool mygo dev -platform ios

ios-build: ## Build See.app for the iOS simulator
	go tool mygo build -platform ios/simulator

build: ## Package this platform for release, without the Dev pane
	go tool mygo build

build-dev: ## Package this platform locally, with the Dev pane
	GOFLAGS=-tags=dev go tool mygo build

see: ## Build the local ./see executable
	go build -o see .

see-dev: ## Build the local ./see executable, with the Dev pane
	go build -tags dev -o see .

install: build ## Package and install on this machine (macOS: /Applications; Linux: ~/.local)
	@$(MAKE) --no-print-directory install-artifact

install-dev: build-dev ## Package with the Dev pane and install on this machine
	@$(MAKE) --no-print-directory install-artifact

# install-artifact installs the package just built under build/. Quit a
# running See first: on macOS this replaces the installed See.app.
install-artifact:
	@case "$$(uname -s)" in \
	Darwin) \
		app=$$(ls -d build/darwin-*/See.app 2>/dev/null | head -1); \
		[ -n "$$app" ] || { echo "no See.app under build/, run make build first" >&2; exit 1; }; \
		dir='$(INSTALL_DIR)'; \
		if [ -z "$$dir" ]; then \
			if [ -w /Applications ]; then dir=/Applications; else dir="$$HOME/Applications"; fi; \
		fi; \
		mkdir -p "$$dir"; \
		rm -rf "$$dir/See.app"; \
		ditto "$$app" "$$dir/See.app"; \
		echo "installed $$dir/See.app (run it: open $$dir/See.app)" ;; \
	Linux) \
		script=$$(ls build/linux-*/install.sh 2>/dev/null | head -1); \
		archive=$$(ls build/linux-*/*.tar.gz 2>/dev/null | head -1); \
		[ -n "$$script" ] && [ -n "$$archive" ] || { echo "no Linux package under build/, run make build first" >&2; exit 1; }; \
		sh "$$script" "$$archive" ;; \
	*) \
		echo "install this platform by hand, from the package under build/ (Windows: see-setup-*.exe)" >&2; exit 1 ;; \
	esac

test: ## Run the Go tests
	CGO_ENABLED=0 go test ./...

test-dev: ## Run the Go tests, including those under the dev tag
	CGO_ENABLED=0 go test -tags dev ./...

vet: ## MyGo's native UI build lifetime check
	go tool mygo vet .

verify: ## Full pre-release check (needs rg, gopls, python3)
	./scripts/verify.sh

fmt: ## Format the Go code
	go fmt ./...

clean: ## Remove local build output
	rm -rf build see
