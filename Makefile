.PHONY: lis lis-test lis-stop
lis:
	docker compose up --build -d
lis-test:
	cd lis && go test -race ./... && go vet ./...
lis-stop:
	docker compose down
