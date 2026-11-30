module go.g3deon.com/pkgs/tests/units/config

go 1.26.0

require (
	go.g3deon.com/pkgs/autoenv v0.1.0
	go.g3deon.com/pkgs/config v0.1.0
	go.g3deon.com/pkgs/encryption v0.1.0
	go.g3deon.com/pkgs/fault v0.1.0
)

require go.yaml.in/yaml/v3 v3.0.6 // indirect

replace go.g3deon.com/pkgs/autoenv => ../../../autoenv

replace go.g3deon.com/pkgs/config => ../../../config

replace go.g3deon.com/pkgs/encryption => ../../../encryption

replace go.g3deon.com/pkgs/fault => ../../../fault
