# Search

Two engines, one API (`GET /api/v1/search`).

| Engine | When used | Features |
|---|---|---|
| Built-in (PostgreSQL full text or SQLite FTS, plus trigram fuzzy) | Always available; used when OpenSearch is off or down, and for searches without a text query | Names, tags, description, text content of plain files, fuzzy names, all filters and facets |
| OpenSearch 2.x (Apache 2.0) | When `opensearch_url` or `HEXARCH_OPENSEARCH_URL` is set, the server answers, and `search_engine` is not `postgres` | Ranked results, typo tolerance, highlights, facets (type, project, device, extension), text from docx, xlsx, pptx, odt, ods, odp and PDF |

Rules that keep it safe:
- The catalog is the source of truth. OpenSearch returns ids only; records and access rights are read from the catalog.
- If OpenSearch is down, search keeps working on the built-in engine and alert `search.opensearch_down` is raised. It clears when the engine returns.
- Settings: `search_engine` (`auto` or `postgres`), `opensearch_url`, `opensearch_user`, `opensearch_password`.
- Reindex after a restore or a long outage: Logs and metrics page, or `POST /api/v1/search/reindex`. Status: `GET /api/v1/search/engine`.
- Docker Compose runs OpenSearch on the internal network only (no published port, security plugin off). It needs about 2 GB RAM and `vm.max_map_count=262144`; the setup script sets both up or warns. `HEXARCH_SEARCH_HEAP=512m` lowers the heap.
- Stop the container to run without it: `docker compose stop opensearch`.
