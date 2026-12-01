module go.g3deon.com/pkgs/tests/integration/redis

go 1.26.0

require (
	go.g3deon.com/pkgs/kvstore v0.0.0
	go.g3deon.com/pkgs/kvstore/redis v0.0.0
)

require (
	github.com/valkey-io/valkey-go v1.0.80 // indirect
	go.g3deon.com/pkgs/fault v0.1.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

replace go.g3deon.com/pkgs/fault => ../../../fault

replace go.g3deon.com/pkgs/kvstore => ../../../kvstore

replace go.g3deon.com/pkgs/kvstore/redis => ../../../kvstore/redis
