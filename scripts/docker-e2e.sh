#!/bin/sh
set -eu

PROJECT=${COMPOSE_PROJECT_NAME:-gostorage-v2-e2e}
COMPOSE_FILE=${COMPOSE_FILE:-docker-compose.yml}
API=${API_URL:-http://127.0.0.1:8080}
TMP_DIR=$(mktemp -d)
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

dc() { docker compose -p "$PROJECT" -f "$COMPOSE_FILE" "$@"; }

echo "Building Go binaries in the Alpine build stage and starting the 10-node stack..."
STORAGE_NODES=10 MAX_NODES=10 dc up --build -d

echo "Waiting for Coordinator..."
TOKEN=$(dc exec -T coordinator printenv INTERNAL_TOKEN | tr -d '\r')
attempt=0
until curl -fsS "$API/internal/v1/metrics" -H "X-Internal-Token: $TOKEN" >/dev/null 2>&1; do
  attempt=$((attempt + 1))
  if [ "$attempt" -ge 60 ]; then
    dc ps
    dc logs --tail=100 coordinator
    exit 1
  fi
  sleep 2
done

dd if=/dev/urandom of="$TMP_DIR/source.bin" bs=1M count=5 status=none
source_sha=$(sha256sum "$TMP_DIR/source.bin" | cut -d ' ' -f 1)
response=$(curl -fsS -F "file=@$TMP_DIR/source.bin" -F 'nodes=10' "$API/api/v1/files")
file_id=$(printf '%s' "$response" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
chunks=$(printf '%s' "$response" | python3 -c 'import json,sys; print(json.load(sys.stdin)["chunks"])')
[ "$chunks" = 10 ] || { echo "expected 10 chunks, got $chunks" >&2; exit 1; }

counts=$(dc exec -T postgres psql -U gostorage -d gostorage_db -Atc "SELECT COUNT(*) || ':' || COUNT(DISTINCT c.storage_node_id) FROM chunks c JOIN uploads u ON u.id=c.upload_id WHERE u.file_id='$file_id'")
[ "$counts" = '10:10' ] || { echo "expected ten chunks on ten nodes, got $counts" >&2; exit 1; }

dc exec -T postgres psql -U gostorage -d gostorage_db -Atc "SELECT n.name || ':' || c.storage_key FROM chunks c JOIN uploads u ON u.id=c.upload_id JOIN storage_nodes n ON n.id=c.storage_node_id WHERE u.file_id='$file_id' ORDER BY c.chunk_index" |
while IFS=: read -r node storage_key; do
  magic=$(dc exec -T "$node" sh -c "head -c 4 '/data/$storage_key.chunk'" | tr -d '\r\n')
  [ "$magic" = GSE2 ] || { echo "chunk on $node is not encrypted" >&2; exit 1; }
done

curl -fsS "$API/api/v1/files/$file_id/content" -o "$TMP_DIR/download.bin"
download_sha=$(sha256sum "$TMP_DIR/download.bin" | cut -d ' ' -f 1)
[ "$source_sha" = "$download_sha" ] || { echo "download checksum mismatch" >&2; exit 1; }
cmp "$TMP_DIR/source.bin" "$TMP_DIR/download.bin"

echo "PASS: 5 MiB upload/download, AES-GCM ciphertext, ten distinct nodes, SHA-256 round trip ($file_id)"
