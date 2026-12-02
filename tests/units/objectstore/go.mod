module go.g3deon.com/pkgs/tests/units/objectstore

go 1.26.0

require (
	go.g3deon.com/pkgs/fault v0.1.0
	go.g3deon.com/pkgs/objectstore v0.1.0
	go.g3deon.com/pkgs/objectstore/local v0.1.0
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/klauspost/compress v1.19.2 // indirect
	github.com/klauspost/cpuid/v2 v2.4.0 // indirect
	github.com/klauspost/crc32 v1.3.0 // indirect
	github.com/minio/crc64nvme v1.1.1 // indirect
	github.com/minio/md5-simd v1.1.2 // indirect
	github.com/minio/minio-go/v7 v7.4.1 // indirect
	github.com/philhofer/fwd v1.2.0 // indirect
	github.com/rs/xid v1.6.0 // indirect
	github.com/tinylib/msgp v1.6.4 // indirect
	github.com/zeebo/xxh3 v1.1.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/crypto v0.57.0 // indirect
	golang.org/x/net v0.60.0 // indirect
	golang.org/x/text v0.42.0 // indirect
	gopkg.in/ini.v1 v1.67.3 // indirect
)

require (
	go.g3deon.com/pkgs/autoenv v0.1.0 // indirect
	go.g3deon.com/pkgs/config v0.1.0
	go.g3deon.com/pkgs/encryption v0.1.0
	go.g3deon.com/pkgs/objectstore/s3 v0.1.0
	golang.org/x/sys v0.50.0 // indirect
)

replace go.g3deon.com/pkgs/fault => ../../../fault

replace go.g3deon.com/pkgs/objectstore => ../../../objectstore

replace go.g3deon.com/pkgs/objectstore/local => ../../../objectstore/local

replace go.g3deon.com/pkgs/objectstore/s3 => ../../../objectstore/s3

replace go.g3deon.com/pkgs/config => ../../../config

replace go.g3deon.com/pkgs/autoenv => ../../../autoenv

replace go.g3deon.com/pkgs/encryption => ../../../encryption
