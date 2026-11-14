# Quickstart

This procedure applies after milestone 1 is complete.

## Run the Go service

1. Start the database and the Go service.

```bash
docker compose up --build db go-app
```

   A new `db` volume creates the database `minidoodle_go` from `go/docker/initdb/`.
   An existing volume needs the database once:

```bash
docker compose exec db psql -U minidoodle -d minidoodle -c 'CREATE DATABASE minidoodle_go OWNER minidoodle;'
```

2. Send a request to the service. The service listens on port 8082.

```bash
curl -H 'X-User-Id: 11111111-1111-1111-1111-111111111111' http://localhost:8082/api/v1/slots
```

3. Do a check of the health endpoint.

```bash
curl http://localhost:8082/actuator/health
```

## Run the Go tests

Docker must run. The tests start PostgreSQL with Testcontainers.

```bash
cd go && make check
```

## Run the load test against Go

```bash
LOADTEST_HOST_URL=http://localhost:8082 loadtest/run.sh
```

## Update the migration copies

After a change to a Java migration file, copy the files.

```bash
cd go && make sync-migrations
```
