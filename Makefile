.PHONY: all test cli wasm eext web clean

VERSION := 0.6.0
GOROOT := $(shell go env GOROOT)

all: test cli wasm web eext

test:
	go test -count=1 ./pkg/...

cli:
	mkdir -p dist pkg/lcedacli/scripts
	cp extension/iframe/capture.js pkg/lcedacli/scripts/capture.js
	cp extension/iframe/apply.js pkg/lcedacli/scripts/apply.js
	go build -o dist/schlayout ./cmd/schlayout

wasm:
	mkdir -p dist
	GOOS=js GOARCH=wasm go build -ldflags="-s -w" -o dist/schlayout.wasm ./cmd/wasm
	cp "$(GOROOT)/lib/wasm/wasm_exec.js" dist/wasm_exec.js

web: wasm
	cp dist/schlayout.wasm web/schlayout.wasm
	cp dist/wasm_exec.js web/wasm_exec.js
	cp testdata/messy_mcu_power.scene.json web/demo.scene.json
	cp testdata/ceshi_p1_real.scene.json web/demo_stm32.scene.json
	cp testdata/esp32_p2_usb_real.scene.json web/demo_esp32_p2.scene.json
	cp testdata/official_badge_294p.scene.json web/demo_official_badge.scene.json

eext: wasm
	mkdir -p dist
	cp dist/schlayout.wasm extension/iframe/schlayout.wasm
	cp dist/wasm_exec.js extension/iframe/wasm_exec.js
	cp testdata/messy_mcu_power.scene.json extension/iframe/demo.scene.json
	cp testdata/ceshi_p1_real.scene.json extension/iframe/demo_stm32.scene.json
	python3 -c "import os,zipfile; z=zipfile.ZipFile('dist/schlayout_v$(VERSION).eext','w',zipfile.ZIP_DEFLATED,compresslevel=9); \
		[z.write(os.path.join(r,f), os.path.relpath(os.path.join(r,f),'extension')) \
		for r,_,fs in os.walk('extension') for f in fs if not f.startswith('.')]; z.close()"
	ls -lh dist/schlayout_v$(VERSION).eext

clean:
	rm -rf dist web/schlayout.wasm web/wasm_exec.js web/demo.scene.json web/demo_stm32.scene.json web/demo_esp32_p2.scene.json web/demo_official_badge.scene.json \
		extension/iframe/schlayout.wasm extension/iframe/wasm_exec.js extension/iframe/demo.scene.json extension/iframe/demo_stm32.scene.json
