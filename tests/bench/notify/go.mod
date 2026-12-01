module go.g3deon.com/pkgs/tests/bench/notify

go 1.26.0

replace go.g3deon.com/pkgs/fault => ../../../fault

replace go.g3deon.com/pkgs/notify => ../../../notify

replace go.g3deon.com/pkgs/notify/email => ../../../notify/email

replace go.g3deon.com/pkgs/notify/whatsapp => ../../../notify/whatsapp

require (
	go.g3deon.com/pkgs/notify v0.1.0
	go.g3deon.com/pkgs/notify/email v0.1.0
	go.g3deon.com/pkgs/notify/whatsapp v0.1.0
)

require go.g3deon.com/pkgs/fault v0.1.0 // indirect
