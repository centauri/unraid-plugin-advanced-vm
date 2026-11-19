.PHONY: build test

build:
	python3 packaging/notices.py
	python3 packaging/build.py --version 2026.11.19a

test:
	go vet ./...
	npm run typecheck
	npm run check:locales
	python3 tests/check_package.py
	python3 tests/web_assets.py
	python3 tests/web_gateway.py
