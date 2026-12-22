module github.com/gandhi-gravity/gandhi-gravity/packages/cli

go 1.26.0

require (
	github.com/gandhi-gravity/gandhi-gravity/packages/daemon v0.0.0
	github.com/gandhi-gravity/gandhi-gravity/packages/vault v0.0.0
	golang.org/x/term v0.27.0
)

require (
	al.essio.dev/pkg/shellescape v1.5.1 // indirect
	connectrpc.com/connect v1.21.1 // indirect
	github.com/danieljoos/wincred v1.2.2 // indirect
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/gandhi-gravity/gandhi-gravity/packages/proto v0.0.0 // indirect
	github.com/godbus/dbus/v5 v5.1.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/zalando/go-keyring v0.2.6 // indirect
	golang.org/x/crypto v0.31.0 // indirect
	golang.org/x/sys v0.49.0 // indirect
	google.golang.org/protobuf v1.36.11 // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
	modernc.org/sqlite v1.64.0 // indirect
)

replace github.com/gandhi-gravity/gandhi-gravity/packages/daemon => ../daemon

replace github.com/gandhi-gravity/gandhi-gravity/packages/proto => ../proto

replace github.com/gandhi-gravity/gandhi-gravity/packages/vault => ../vault
