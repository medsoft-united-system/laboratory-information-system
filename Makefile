HIS_DIR ?= ../hospital-information-system
HIS_SECURITY_DIR ?= $(HOME)/.local/share/MedSoft/development-security/408944
HIS_INTEGRATION_SECURITY_DIR ?= $(HIS_SECURITY_DIR)-lab3
LAB3_NETWORK ?= medsoft-lab3
quote = '$(subst ','"'"',$(1))'

.PHONY: lis lis-test lis-test-integration lis-stop lis-his run-all integration-smoke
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

lis-his:
	docker compose -f compose.yaml -f compose.his.yaml up --build -d
run-all:
	python3 scripts/run_all.py --his-source $(call quote,$(HIS_DIR)) --security-directory $(call quote,$(HIS_SECURITY_DIR)) --integration-directory $(call quote,$(HIS_INTEGRATION_SECURITY_DIR)) --network $(call quote,$(LAB3_NETWORK))
integration-smoke:
	python3 scripts/verify_his_integration.py --his-source $(call quote,$(HIS_DIR))
