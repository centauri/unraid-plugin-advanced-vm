.PHONY: test build browser

test:
	go test -race ./...
	go vet ./...
	npm run typecheck
	npm run check:locales
	python3 tests/check_package.py
	python3 tests/web_gateway.py
	python3 tests/web_assets.py

browser:
	npm run build
	npm run test:browser

build:
	python3 packaging/notices.py
	python3 packaging/build.py
