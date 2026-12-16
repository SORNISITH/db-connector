# Shortcuts for the local database services in docker-compose.yml.
PG_CONTAINER    ?= nzshare-db
MYSQL_CONTAINER ?= nzshare-mysql
POSTGRES_DB     ?= nzshare
POSTGRES_USER   ?= nzshare
MYSQL_DATABASE  ?= nzshare
MYSQL_USER      ?= nzshare
MYSQL_PASSWORD  ?= nzshare

.PHONY: up down reset ps logs psql mysql adminer test test-integration

up: ## start PostgreSQL and MySQL
	docker compose up -d db mysql

down: ## stop the services (keeps data)
	docker compose down

reset: ## stop the services and delete their data volumes
	docker compose down -v

ps: ## show container status
	docker compose ps

logs: ## follow service logs
	docker compose logs -f --tail=100

psql: ## open a PostgreSQL shell
	docker exec -it $(PG_CONTAINER) psql -U $(POSTGRES_USER) -d $(POSTGRES_DB)

mysql: ## open a MySQL shell
	docker exec -it $(MYSQL_CONTAINER) mysql -u $(MYSQL_USER) -p$(MYSQL_PASSWORD) $(MYSQL_DATABASE)

adminer: ## start the optional Adminer web UI on 127.0.0.1:8080
	docker compose --profile tools up -d adminer

test: ## run unit tests (integration tests skip without services)
	go test ./...

test-integration: up ## start the services and run every test
	go test ./...
