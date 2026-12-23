#!/usr/bin/env bash
# Copy this service's produced-event schema file into DEST, renamed to its
# PascalCase Glue name.
#
# schema-gov extract 0.4 writes snake_case filenames under
# internal/adapter/outbound/events/schemas/, but schema-gov
# diff/register/prune/usage-check take a schema's name from its file stem and
# need the PascalCase Glue name every other reference uses
# (events.ProducedSchemas' keys, api/asyncapi.yaml). Against the snake_case
# stems, prune lists every live schema as an orphan. A `case` statement keeps
# this runnable under macOS's /bin/bash 3.2. A new schema needs one line below.
#
# The iam-catalog-events registry is single-producer, so there is no
# shared-registry exclusion list here.
#
# Usage: stage-produced-event-schemas.sh DEST
set -euo pipefail

DEST="${1:?destination directory required}"
SRC="${SCHEMA_SRC:-internal/adapter/outbound/events/schemas}"

name_for() {
  case "$1" in
    department_catalog_changed) echo DepartmentCatalogChanged ;;
    plan_catalog_changed)       echo PlanCatalogChanged ;;
    role_catalog_changed)       echo RoleCatalogChanged ;;
    *)                          echo "" ;;
  esac
}

mkdir -p "$DEST"

shopt -s nullglob
copied=0
for file in "$SRC"/*.json; do
  stem=$(basename "$file" .json)
  name=$(name_for "$stem")
  [ -n "$name" ] || continue
  cp "$file" "$DEST/${name}.json"
  copied=$((copied + 1))
done

if [ "$copied" -eq 0 ]; then
  echo "no produced schemas staged into $DEST" >&2
  exit 1
fi
echo "staged $copied produced schema(s) into $DEST"
