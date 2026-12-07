# Diagrams

Rendered from the Graphviz sources in the specification (Appendix D and E). Source `.dot`, `.png` and `.svg` are kept together. Re-render: `dot -Tsvg figNN.dot -o figNN.svg`.

| File | Shows |
|---|---|
| fig01 | System context: acquisition points, interfaces, archive server, JBOD |
| fig02 | Interfaces and components |
| fig03 | Data flow: ingest (DFD, write path) |
| fig04 | Data flow: read request |
| fig05 | Mirror set state machine |
| fig06 | Physical deployment: servers, JBOD, standby, alert targets (spec rev 2) |
| fig07 | Disk replacement flow |
| fig08 | Ingest pipeline with staging, hashing, extraction |
| fig09 | Policy and placement |
| fig10 | Locate and replace workflow |
| fig11 | Active/standby servers on one JBOD |

Entity-relationship: the catalog tables are created in `internal/core/db.go` (tables `files`, `file_copies`, `disks`, `sets`, `users`, `roles`, `audit`, `jobs`, `alerts`, `logs`, `webhooks`, `token_scopes`). `er-catalog.dot` below is generated from that schema.
