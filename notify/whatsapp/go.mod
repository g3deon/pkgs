module go.g3deon.com/pkgs/notify/whatsapp

go 1.26.0

require (
	go.g3deon.com/pkgs/fault v0.1.0
	go.g3deon.com/pkgs/notify v0.1.0
)

// notify is not tagged yet; the line goes away when it is, and notify v0.1.0 stays required.
replace go.g3deon.com/pkgs/notify => ..
