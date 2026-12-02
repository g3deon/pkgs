module go.g3deon.com/pkgs/tests/bench/kvstore

go 1.26.0

require (
	github.com/redis/go-redis/v9 v9.24.1
	github.com/redis/rueidis v1.0.80
	github.com/valkey-io/valkey-go v1.0.80
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	go.g3deon.com/pkgs/fault v0.1.0 // indirect
	go.uber.org/atomic v1.12.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

require (
	go.g3deon.com/pkgs/kvstore v0.1.0
	go.g3deon.com/pkgs/kvstore/redis v0.1.0
)

replace (
	go.g3deon.com/pkgs/fault => ../../../fault
	go.g3deon.com/pkgs/kvstore => ../../../kvstore
	go.g3deon.com/pkgs/kvstore/redis => ../../../kvstore/redis
)
