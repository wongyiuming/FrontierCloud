# Plain SQLite schema

The Plain project uses SQLite generation 16. A new, empty database receives
the definitions in [0016-schema.json](sqlite/0016-schema.json) in one
transaction. The application checks an existing database against the embedded
generation, tables, columns and indexes before opening the media volume.
Use an independent data directory for this project. Startup rejects an
incompatible schema and leaves its business records untouched.

The `owner_control_fence` table coordinates node ownership changes. Upload
reservations bind the selected node, file path, size and SHA-256 checksum.
Node credentials and account authentication retain their own protections.

Replace the canonical snapshot and increment its generation when changing
the database schema.
