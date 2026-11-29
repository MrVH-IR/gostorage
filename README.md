# Go Distributed File Storage

An educational distributed file storage system built with Go and PostgreSQL. The Coordinator splits each file into byte ranges and stores the encrypted chunks on independent Storage Nodes. PostgreSQL stores metadata and wrapped encryption keys only; file contents remain on node volumes.

## Version 2

- Choose how many healthy Storage Nodes to use for each upload with the `nodes` multipart field. The default is 2, independent of how many nodes are online. The configured maximum is controlled by `MAX_NODES` (2–256).
- Files are split evenly across the requested number of distinct nodes. Placement is fixed for each upload. There is no replication or recovery from permanent node loss.
- Each file uses AES-256-GCM encryption before data leaves the Coordinator. In master-key mode, a random data key is generated per file and only its authenticated, encrypted envelope is stored in PostgreSQL. Storage Nodes receive ciphertext and do not have decryption keys.
- Configure `ENCRYPTION_MASTER_KEY` on the Coordinator as 32 raw bytes or Base64 encoding of 32 bytes to enable generated per-file keys. Keep it backed up: losing it makes files encrypted in this mode unrecoverable.
- The default maximum file size is 100 MiB, configurable with `MAX_FILE_BYTES`. The Coordinator uses temporary disk files for encrypted uploads and validated downloads; allow temporary storage space for the operation.
- Version 2 starts from a clean development schema. Use a new development database before applying the baseline migration; existing data is intentionally not migrated.

## Run with Docker Compose

Install Docker and Docker Compose, then run:

```sh
docker compose up --build
```

Compose starts PostgreSQL on host port `5433`, ten independent Storage Nodes, and the Coordinator on port `8080`. Migration runs before the Coordinator. Set `INTERNAL_TOKEN` and `ENCRYPTION_MASTER_KEY` in `.env` for non-local use. The master key must be exactly 32 bytes or Base64 encoding of 32 bytes; generate one with `openssl rand -base64 32`.

Compose health checks for each node:

```sh
docker compose ps
docker compose exec node1 wget -qO- http://127.0.0.1:8081/internal/v1/health
docker compose exec node10 wget -qO- http://127.0.0.1:8081/internal/v1/health
```

## Upload, list, download, and delete

Upload a file across two nodes (the default):

```sh
curl -f -F 'file=@./example.bin' http://localhost:8080/api/v1/files
```

Choose a different number of nodes explicitly:

```sh
curl -f -F 'file=@./example.bin' -F 'nodes=2' http://localhost:8080/api/v1/files
```

List files and fetch metadata:

```sh
curl -f 'http://localhost:8080/api/v1/files?limit=50'
curl -f http://localhost:8080/api/v1/files/<file-id>
```

Download and compare the original bytes:

```sh
curl -f -o ./downloaded.bin http://localhost:8080/api/v1/files/<file-id>/content
sha256sum ./example.bin ./downloaded.bin
cmp ./example.bin ./downloaded.bin
```

Delete a file (repeating the request is safe):

```sh
curl -f -X DELETE http://localhost:8080/api/v1/files/<file-id>
```


## PostgreSQL and migrations

Set `DATABASE_URL` to a PostgreSQL URL, then apply migrations:

```sh
export DATABASE_URL='postgres://gostorage:gostorage@localhost:5432/gostorage_db?sslmode=disable'
go run ./cmd/migrate up
```

Rollback the most recent migration with `go run ./cmd/migrate down`. Back up the database and node volumes before any rollback on data-bearing environments.

## Tests and development

```sh
make fmt
make test
make vet
make race
make build
```

PostgreSQL integration and end-to-end tests run when `TEST_DATABASE_URL` points to a migrated, dedicated test database:

```sh
TEST_DATABASE_URL='postgres://gostorage:gostorage@localhost:5432/gostorage_db?sslmode=disable' go test ./tests/integration
```

The GitHub Actions workflow runs formatting checks, unit tests, PostgreSQL integration tests, race tests, vet, and builds on pushes and pull requests.

For a container-level end-to-end run with ten independent Storage Nodes and a 5 MiB random file, run `sh scripts/docker-e2e.sh`. This builds the Go binaries in the Alpine build stage and leaves the named test stack running for inspection. The script checks placement on ten distinct nodes, verifies the stored chunk headers are encrypted, downloads the file, and compares SHA-256 and bytes.

## Current limitations

There is no replication, erasure coding, resume upload, S3 API, rebalancing, file versioning, quota, web UI, or multi-user authentication. A permanent loss of any node holding a file chunk can make the whole file unavailable. The Coordinator's master key is required to decrypt files and must be backed up securely.
