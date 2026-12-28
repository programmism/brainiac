# Rehearsing a restore (#516)

CI exercises the backup round trip on synthetic data every run. That proves the mechanism; it does not
prove *your* dumps are restorable. A dump nobody has restored is a hope, not a backup.

## Never against the default project

`docker compose` without `-p` uses the default project, which on a stand is the live stack — and the
MCP server runs inside its `app` container. Restoring a real dump through it, "just to check", would
overwrite the memory the dump exists to protect. So the drill gets a project of its own, the same way
the eval stand does ([docs/eval.md](eval.md)), and `restore.sh` takes `--project` for exactly this.

## The drill

```bash
DUMP=$(ls -1t backups/brainiac-*.sql.gz | head -1)
gzip -t "$DUMP"                            # intact, at the very least

docker compose -p brainiac-drill -f docker-compose.yml -f docker-compose.eval.yml \
  --env-file .env.example up -d db

# Confirm what you are about to overwrite BEFORE piping a dump into it. These
# two container ids must differ.
docker compose -p brainiac-drill ps -q db
docker compose -p brainiac ps -q db

./scripts/restore.sh --force --project brainiac-drill "$DUMP"
```

## What to check

Compare the drill with live, in one query against each:

```sql
SELECT (SELECT count(*) FROM nodes WHERE status='current'),
       (SELECT count(*) FROM edges WHERE status='current'),
       (SELECT count(*) FROM chunks),
       (SELECT max(version) FROM schema_migrations);
```

The counts should differ only by what was written after the dump was taken, and the migration version
should match. Then check the vectors survived, since they are what a dump is most likely to lose:

```sql
SELECT count(*) FILTER (WHERE embedding IS NOT NULL) || '/' || count(*) FROM chunks;
SELECT count(*) FILTER (WHERE name_embedding IS NOT NULL) || '/' || count(*) FROM nodes;
```

## Afterwards

```bash
docker compose -p brainiac-drill down -v     # the project AND its volume
docker compose -p brainiac ps                # the live stack, still up
```

Tear down only `brainiac-drill`. `make down` or a bare `docker compose down` would take the live stack
and the MCP server with it.
