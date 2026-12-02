module go.g3deon.com/pkgs/tests/integration/rabbitmq

go 1.26.0

require (
	github.com/rabbitmq/amqp091-go v1.17.0
	go.g3deon.com/pkgs/fault v0.1.0
	go.g3deon.com/pkgs/messaging v0.1.0
	go.g3deon.com/pkgs/messaging/rabbitmq v0.1.0
)

replace go.g3deon.com/pkgs/fault => ../../../fault

replace go.g3deon.com/pkgs/messaging => ../../../messaging

replace go.g3deon.com/pkgs/messaging/rabbitmq => ../../../messaging/rabbitmq
