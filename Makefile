.PHONY: mac-app

mac-app:
	@test "$$(uname -s)" = Darwin || { echo "mac-app requires macOS"; exit 1; }
	mkdir -p Torro.app/Contents/MacOS Torro.app/Contents/Resources
	go build -o Torro.app/Contents/Resources/torro ./cmd/torro
	MACOSX_DEPLOYMENT_TARGET=12.0 xcrun swiftc -framework AppKit mac/Torro.swift -o Torro.app/Contents/MacOS/Torro
	install -m 644 mac/Info.plist Torro.app/Contents/Info.plist
	install -m 644 LICENSE Torro.app/Contents/Resources/LICENSE
	install -m 755 mac/Torro.command Torro.app/Contents/Resources/Torro.command
	plutil -lint Torro.app/Contents/Info.plist
	codesign --force --sign - Torro.app/Contents/Resources/torro
	codesign --force --sign - Torro.app
	codesign --verify --deep --strict Torro.app
