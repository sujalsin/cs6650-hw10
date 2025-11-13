.PHONY: build test docker-build compose-up compose-down

build:
	go build ./...

test:
	go test ./...

docker-build:
	docker build -t leader-follower:latest .

compose-up:
	docker compose up --build

compose-down:
	docker compose down -v
