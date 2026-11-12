.PHONY: lis lis-test lis-test-integration lis-stop
lis:
	docker compose up --build -d
lis-test:
	cd lis && go test -race -count=1 -timeout 120s ./... && go vet ./... && go build ./...
	python3 -m unittest discover -s scripts/tests -v
lis-test-integration:
	@test -n "$$LIS_TEST_DB_DSN" || { echo "Set LIS_TEST_DB_DSN to a separate test database" >&2; exit 1; }
	$(MAKE) lis-test
lis-stop:
	docker compose down
