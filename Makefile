PI ?= pi@pi.local

.PHONY: pi run test update

pi:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o bin/pi-radio .

run:
	go run .

test:
	go vet ./... && go test -race ./...

# Build, copy to the Pi and restart. Another address: make update PI=pi@192.168.1.20
update: pi
	ssh $(PI) 'mkdir -p ~/opt ~/.config/systemd/user'
	scp bin/pi-radio $(PI):opt/pi-radio.new
	scp systemd/pi-radio.service $(PI):.config/systemd/user/
	ssh $(PI) 'mv ~/opt/pi-radio.new ~/opt/pi-radio && systemctl --user daemon-reload && systemctl --user enable pi-radio && systemctl --user restart pi-radio && sleep 2 && systemctl --user status pi-radio --no-pager'
