module github.com/gandhi-gravity/gandhi-gravity/packages/cli

go 1.24

require (
	github.com/gandhi-gravity/gandhi-gravity/packages/vault v0.0.0
	golang.org/x/term v0.27.0
)

require (
	al.essio.dev/pkg/shellescape v1.5.1 // indirect
	github.com/danieljoos/wincred v1.2.2 // indirect
	github.com/godbus/dbus/v5 v5.1.0 // indirect
	github.com/zalando/go-keyring v0.2.6 // indirect
	golang.org/x/crypto v0.31.0 // indirect
	golang.org/x/sys v0.28.0 // indirect
)

replace github.com/gandhi-gravity/gandhi-gravity/packages/vault => ../vault
