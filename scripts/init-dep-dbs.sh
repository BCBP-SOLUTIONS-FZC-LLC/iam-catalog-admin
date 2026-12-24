#!/usr/bin/env bash
# Creates databases and application roles for iam-catalog-admin and all
# dependency services that share this Postgres instance.
# Runs once on first container start via docker-entrypoint-initdb.d/.
set -euo pipefail

psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" <<-EOSQL

  -- ── catalog-admin ───────────────────────────────────────────────────────
  CREATE ROLE catalog_admin_app WITH LOGIN PASSWORD 'changeme';
  GRANT ALL PRIVILEGES ON DATABASE catalog_admin TO catalog_admin_app;

  -- ── iam-org-membership ───────────────────────────────────────────────────
  CREATE DATABASE org_membership;
  GRANT ALL PRIVILEGES ON DATABASE org_membership TO postgres;

  -- ── iam-group-mapping ────────────────────────────────────────────────────
  CREATE DATABASE group_mapping;
  GRANT ALL PRIVILEGES ON DATABASE group_mapping TO postgres;

  -- ── iam-audit-log ────────────────────────────────────────────────────────
  CREATE DATABASE audit_log;
  GRANT ALL PRIVILEGES ON DATABASE audit_log TO postgres;

  -- ── iam-realm-provisioner ────────────────────────────────────────────────
  CREATE DATABASE realm_provisioner;
  GRANT ALL PRIVILEGES ON DATABASE realm_provisioner TO postgres;

EOSQL

echo "Dependency databases created."
