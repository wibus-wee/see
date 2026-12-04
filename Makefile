# See 的常用命令。`make` 或 `make help` 列出全部。
#
# dev 模式用来手动看 UI 样式，比如 toast：Dev 面板在 Settings 里，dev 构建
# 一启动就有；Advanced 里的 Dev Mode 开关可以隐藏它。面板只在构建带 dev 标签
# 时存在，发版用的 `go tool mygo build` 不带，产物里没有。
#
# 安装到本机：make install / make install-dev。

# 安装位置：留空则 macOS 用 /Applications（写不了就退到 ~/Applications）。
INSTALL_DIR ?=

.DEFAULT_GOAL := help
.PHONY: help dev run build build-dev see see-dev test test-dev vet verify fmt clean \
	install install-dev install-artifact

help: ## 列出这些命令
	@grep -E '^[a-z-]+:.*?## ' $(MAKEFILE_LIST) | sed 's/:.*## /\t/' | expand -t 20

dev: ## 开发模式热重载，Settings 里直接有 Dev 面板
	GOFLAGS=-tags=dev go tool mygo dev

run: ## 不带 Dev 面板的热重载
	go tool mygo dev

build: ## 打包当前平台（发版用，产物里没有 Dev 面板）
	go tool mygo build

build-dev: ## 本地打包，带 Dev 面板
	GOFLAGS=-tags=dev go tool mygo build

see: ## 编译本地可执行文件 ./see
	go build -o see .

see-dev: ## 编译本地可执行文件 ./see，带 Dev 面板
	go build -tags dev -o see .

install: build ## 打包并安装到本机（macOS: /Applications；Linux: ~/.local）
	@$(MAKE) --no-print-directory install-artifact

install-dev: build-dev ## 打包带 Dev 面板的版本并安装到本机
	@$(MAKE) --no-print-directory install-artifact

# install-artifact 把 build/ 里刚打好的包安装到本机。先退出正在运行的 See：
# macOS 会替换掉已安装的 See.app。
install-artifact:
	@case "$$(uname -s)" in \
	Darwin) \
		app=$$(ls -d build/darwin-*/See.app 2>/dev/null | head -1); \
		[ -n "$$app" ] || { echo "build/ 里没有 See.app，先跑 make build" >&2; exit 1; }; \
		dir='$(INSTALL_DIR)'; \
		if [ -z "$$dir" ]; then \
			if [ -w /Applications ]; then dir=/Applications; else dir="$$HOME/Applications"; fi; \
		fi; \
		mkdir -p "$$dir"; \
		rm -rf "$$dir/See.app"; \
		ditto "$$app" "$$dir/See.app"; \
		echo "已安装 $$dir/See.app（运行它：open $$dir/See.app）" ;; \
	Linux) \
		script=$$(ls build/linux-*/install.sh 2>/dev/null | head -1); \
		archive=$$(ls build/linux-*/*.tar.gz 2>/dev/null | head -1); \
		[ -n "$$script" ] && [ -n "$$archive" ] || { echo "build/ 里没有 Linux 包，先跑 make build" >&2; exit 1; }; \
		sh "$$script" "$$archive" ;; \
	*) \
		echo "这个平台的安装请手动跑 build/ 里的安装包（Windows: see-setup-*.exe）" >&2; exit 1 ;; \
	esac

test: ## 跑 Go 测试
	CGO_ENABLED=0 go test ./...

test-dev: ## 跑 Go 测试，含 dev 标签下的测试
	CGO_ENABLED=0 go test -tags dev ./...

vet: ## MyGo 的 UI 生命周期检查
	go tool mygo vet .

verify: ## 发版前的完整检查（需要 rg、gopls、python3）
	./scripts/verify.sh

fmt: ## 格式化 Go 代码
	go fmt ./...

clean: ## 删除本地构建产物
	rm -rf build see
