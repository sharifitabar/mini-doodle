# ADR 0004: Migrations in the Go service

Status: Superseded.
Date: 2026-11-14

On 2026-12-04, the project removed the Go and Python services.
The Java service is the only service. This decision does not apply now.

## Context

The Go service uses the same schema as the Java service.
The Java service owns the schema. Flyway applies its files in `src/main/resources/db/migration`.
The Python service applies these files with its own runner. It had to match the Flyway checksums.
The Go service uses its own database, `minidoodle_go`.
The Go service does not need `flyway_schema_history`.

`goose` does not read the Flyway file names or the Flyway file format.
A file name such as `V1__init.sql` has no `goose` version. The files have no `-- +goose Up` marker.
A change to the files would break the Java service.

## Decision

Embed byte-identical copies of the Java migration files in the Go module.
Register each file with `goose` as a Go migration that runs the SQL text.
`goose` keeps the history in its own table.
A test compares each copy with the Java file. A make target copies the files.

## Alternatives

- Write a runner that records rows in `flyway_schema_history`. This is the Python method. It needs checksum code and it caused an error.
- Copy the files and add `goose` markers. This changes the content. The two sets of files can then differ.
- Make a shared migration folder for all services. This moves the Java files and it changes the Java build.

## Consequences

The Java files stay the only schema source.
The Go module holds copies. The drift test finds a difference.
The Go service cannot share a database with the Java service. Their migration history tables differ.
A new Java migration needs one more step: run `make sync-migrations`.
