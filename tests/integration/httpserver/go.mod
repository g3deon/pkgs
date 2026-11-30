module go.g3deon.com/pkgs/tests/integration/httpserver

go 1.26.0

require (
	go.g3deon.com/pkgs/fault v0.0.0
	go.g3deon.com/pkgs/httpserver v0.0.0
	go.g3deon.com/pkgs/logger v0.0.0
)

require go.g3deon.com/pkgs/fieldmask v0.0.0 // indirect

replace go.g3deon.com/pkgs/fault => ../../../fault

replace go.g3deon.com/pkgs/fieldmask => ../../../fieldmask

replace go.g3deon.com/pkgs/httpserver => ../../../httpserver

replace go.g3deon.com/pkgs/logger => ../../../logger
