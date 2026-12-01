module go.g3deon.com/pkgs/tests/units/objectstore

go 1.26.0

require (
	go.g3deon.com/pkgs/fault v0.1.0
	go.g3deon.com/pkgs/objectstore v0.0.0
	go.g3deon.com/pkgs/objectstore/local v0.0.0
)

require go.yaml.in/yaml/v3 v3.0.6 // indirect

require (
	go.g3deon.com/pkgs/autoenv v0.1.0 // indirect
	go.g3deon.com/pkgs/config v0.1.0
	go.g3deon.com/pkgs/encryption v0.1.0
	go.g3deon.com/pkgs/objectstore/s3 v0.0.0
	golang.org/x/sys v0.50.0 // indirect
)

replace go.g3deon.com/pkgs/fault => ../../../fault

replace go.g3deon.com/pkgs/objectstore => ../../../objectstore

replace go.g3deon.com/pkgs/objectstore/local => ../../../objectstore/local

replace go.g3deon.com/pkgs/objectstore/s3 => ../../../objectstore/s3

replace go.g3deon.com/pkgs/config => ../../../config

replace go.g3deon.com/pkgs/autoenv => ../../../autoenv

replace go.g3deon.com/pkgs/encryption => ../../../encryption
