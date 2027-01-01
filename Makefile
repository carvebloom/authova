.PHONY: build test check integration dev-env infrastructure migrate bootstrap demo verify quality-local contract-combination
build:
	go build -trimpath -o bin/authova ./cmd/authova
test:
	go test -race -count=1 ./...
check: quality-code
	files=$$(gofmt -l cmd console/cmd console/internal internal sdk scripts/quality) && test -z "$$files"
	go vet ./...
	go test -race -count=1 ./...
dev-env:
	./scripts/local-test.sh init
infrastructure:
	./scripts/local-test.sh up
migrate: build
	bin/authova migrate
bootstrap: build
	bin/authova bootstrap
integration:
	python3 scripts/tests/go-errors.py
demo:
	./scripts/demo.sh
verify:
	./scripts/verify.sh

# Creates an owned disposable MySQL fixture.
quality-local:
	python3 scripts/tests/go-errors.py
contract-combination:
	python3 scripts/verify-contract-combination.py

.PHONY: build-all ent migration-hash migration-test
build-all:
	go build -trimpath -o bin/authova ./cmd/authova
	go build -trimpath -o bin/authova-console ./console/cmd/authova-console
	go build -trimpath -o bin/authova-query ./contracts/cmd/authova-query
ent:
	python3 scripts/generate-ent.py
migration-hash:
	go run ./cmd/migration-hash
migration-test:
	python3 scripts/tests/go-errors.py --focused

.PHONY: boundaries
boundaries:
	python3 scripts/migration/check-boundaries.py

.PHONY: api api-check api-tools
api:
	python3 scripts/generate-api.py
api-check:
	python3 scripts/generate-api.py --check
api-tools:
	python3 scripts/generate-api.py --install-tools

.PHONY: ent-check
ent-check:
	python3 scripts/generate-ent.py --check


.PHONY: schema-plan schema-plan-test
schema-plan:
	go build -trimpath -o bin/schema-plan ./cmd/schema-plan
schema-plan-test:
	python3 scripts/migration/quality.py --evidence .migration/schema-plan-gates --test-run '^Test(Atlas|EntPhysicalMapping|VersionCatalog|Maintenance|Migration|FoldIndexesUpgrade|GuardedMigration|StorageContract|MySQLConventions)'

.PHONY: migration-upgrade-test
migration-upgrade-test: build
	python3 scripts/migration/upgrade-gates.py --evidence .migration/v1-upgrade-gates

# Layered aliases supplement the legacy test/check/verify contracts. See TESTING.md.
TEST_DATABASE_DIALECT ?= mysql
.PHONY: test-discover test-unit test-component test-python test-web test-integration test-race test-e2e generate-check
test-discover:
	python3 -B scripts/test_profiles.py unit --list
	python3 -B scripts/test_profiles.py component --list
	python3 -B scripts/test_profiles.py database --list
	python3 -B scripts/test_profiles.py contract --list
test-unit:
	python3 -B scripts/test_profiles.py unit
	python3 -B scripts/test_profiles.py python-unit
test-component:
	python3 -B scripts/test_profiles.py component
	$(MAKE) test-python test-web
test-python:
	python3 -B scripts/test_profiles.py python
test-web:
	npm --prefix console/web test -- --maxWorkers=2
# Requires an already provisioned, isolated fixture. Does not create or migrate it.
test-integration:
	python3 -B scripts/test_profiles.py database --dialect $(TEST_DATABASE_DIALECT) --race
.PHONY: coverage-integration
coverage-integration:
	python3 -B scripts/test_profiles.py database --dialect $(TEST_DATABASE_DIALECT) --race --coverage
test-race: test
# Legacy browser specs require an explicitly reviewed disposable .dev fixture.
test-e2e:
	test "$(AUTHOVA_E2E_OWNED_FIXTURE)" = 1
	npm run test:e2e
generate-check: api-check ent-check
	python3 console/scripts/generate-contracts.py --check

.PHONY: quality-code quality-coverage benchmark
quality-code: boundaries
	go run ./scripts/quality
quality-coverage:
	python3 -B scripts/quality/coverage.py
benchmark:
	go test -run '^$$' -bench '^(BenchmarkJobPage|BenchmarkReportBatch|BenchmarkTokenProfileCPU|BenchmarkSignerPair)$$' -benchmem -count=3 -p=1 ./internal/application ./internal/protocol

# Dedicated, opt-in campaign. The Go tests verify ownership before any fixture write.
.PHONY: test-scale
test-scale:
	AUTHOVA_TEST_DIRECTORY_SCALE=100000 AUTHOVA_TEST_DIRECTORY_LOAD=120s go test -count=1 -v -timeout=10m -parallel=3 -run '^(TestLoginAndRefreshIsolation|TestDashboardBatch|TestSyntheticDirectoryProjection)$$' ./internal/integration -args -login-samples=50 -login-workers=3

.PHONY: build-router test-auto-failover
build-router:
	go build -trimpath -o bin/authova-router ./cmd/authova-router
test-auto-failover:
	python3 -B scripts/automatic-failover.py

.PHONY: test-auto-failover-browser
test-auto-failover-browser:
	python3 -B scripts/automatic-failover.py --browser

.PHONY: test-ha-template test-login-burst test-mysql-lifecycle
test-mysql-lifecycle:
	python3 -B scripts/mysql_lifecycle.py

test-ha-template:
	python3 -B scripts/automatic-failover.py --lane template

.PHONY: test-login-managed test-login-replicas
test-login-managed: LOGIN_PROFILE = -login-managed
test-login-replicas: LOGIN_PROFILE = -login-managed -login-peer
test-login-burst test-login-managed test-login-replicas:
	@test -n "$$AUTHOVA_TEST_MYSQL_DSN" && test -n "$$AUTHOVA_TEST_DISPOSABLE_DATABASE"
	@set -e; for clients in 50 100 200; do \
		go test -count=1 -v -parallel=$$clients -run '^TestLoginAndRefreshIsolation$$' ./internal/integration -args -login-samples=200 -login-burst -login-workers=$$clients $(LOGIN_PROFILE); \
	done

.PHONY: test-login-latency
test-login-latency:
	@test -n "$$AUTHOVA_TEST_MYSQL_DSN" && test -n "$$AUTHOVA_TEST_DISPOSABLE_DATABASE"
	GOMAXPROCS=8 go test -count=1 -v -parallel=200 -run '^TestLoginAndRefreshIsolation$$' ./internal/integration -args -login-samples=200 -login-workers=200 -login-burst -login-managed -login-slots=5 -login-app-slots=2 -login-p95-limit=5s

# Opt-in, serial only. Use the pinned utf8mb4 test DSN from TESTING.md.
.PHONY: test-login-latency-pair
test-login-latency-pair:
	@test -n "$$AUTHOVA_TEST_MYSQL_DSN" && test -n "$$AUTHOVA_TEST_DISPOSABLE_DATABASE"
	@set -e; for profile in '-login-slots=5 -login-app-slots=2' '-login-peer -login-slots=4 -login-app-slots=1'; do \
		GOMAXPROCS=8 GOGC=100 go test -count=1 -v -parallel=200 -run '^TestLoginAndRefreshIsolation$$' ./internal/integration -args -login-samples=200 -login-workers=200 -login-burst -login-managed -login-p95-limit=5s -refresh-p95-limit=250ms $$profile; \
	done

.PHONY: test-login-sustained
test-login-sustained:
	@test -n "$$AUTHOVA_TEST_MYSQL_DSN" && test -n "$$AUTHOVA_TEST_DISPOSABLE_DATABASE"
	go test -count=1 -v -parallel=50 -run '^TestLoginAndRefreshIsolation$$' ./internal/integration -args -login-samples=2000 -login-workers=50 -login-burst -login-managed -login-sustained

# Isolated profiles create and remove their own disposable containers.
.PHONY: test-login-smoke test-login-processes test-login-capacity test-login-release test-login-endurance
test-login-smoke:
	python3 -B scripts/login_performance.py --lane smoke

test-login-processes:
	python3 -B scripts/login_performance.py --lane cluster

test-login-capacity:
	@set -e; for cpus in 2 4 8; do \
		python3 -B scripts/login_performance.py --lane capacity --cpus $$cpus; \
	done

test-login-endurance:
	python3 -B scripts/login_performance.py --lane sustained --cpus 4

test-login-release: test-login-endurance
	python3 -B scripts/login_performance.py --lane release --cpus 4

.PHONY: test-login-optimized
test-login-optimized:
	python3 -B scripts/login_performance.py --lane optimized --cpus 4

.PHONY: test-login-colocated
test-login-colocated:
	python3 -B scripts/login_performance.py --lane colocated --cpus 4

.PHONY: test-directory-million test-directory-plans test-login-headroom test-login-locality test-mysql-process-loss
test-directory-million:
	python3 -B scripts/directory_capacity.py --users 1000000

test-directory-plans:
	python3 -B scripts/directory_plans.py

test-login-headroom:
	python3 -B scripts/login_performance.py --lane headroom --cpus 4

test-login-locality:
	python3 -B scripts/login_performance.py --lane locality --cpus 4

test-mysql-process-loss:
	python3 -B scripts/automatic-failover.py --lane mysql --process-loss

.PHONY: test-login-dedicated
test-login-dedicated:
	python3 -B scripts/login_performance.py --lane dedicated --cpus 4 --observe-rtt

.PHONY: test-mysql-failover-slo
test-mysql-failover-slo:
	python3 -B scripts/automatic-failover.py --lane mysql --browser --mysql-slo

.PHONY: test-mysql-failover-process-slo test-mixed-million test-mixed-ten-million
test-mysql-failover-process-slo:
	python3 -B scripts/automatic-failover.py --lane mysql --mysql-slo --process-loss

test-mixed-million:
	python3 -B scripts/directory_capacity.py --users 1000000 --mixed

test-mixed-ten-million:
	python3 -B scripts/directory_capacity.py --users 10000000 --mixed
