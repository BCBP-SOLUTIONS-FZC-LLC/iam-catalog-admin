#!/usr/bin/env bash
# Floci ready-hook — provisions the iam-catalog-admin messaging topology.
# Runs automatically on container start via the volume mount to
# /etc/floci/init/ready.d/.
#
# Creates:
#   1 SNS topic  — iam-catalog-events
#   4 SQS queues — catalog-orgm-q + DLQ, catalog-groupmap-q + DLQ
#   2 SNS→SQS subscriptions — each filtered to EventType=DepartmentCatalogChanged
#
# No Glue Schema Registry — catalog-admin publishes plain CloudEvents 1.0 JSON
# (no Glue wire-format header, no GlueCodec). Consumers decode messages directly
# as JSON without a Glue client. See api/asyncapi.yaml for the event contract.
#
# The docker-compose `floci` service mounts this script at
# /etc/floci/init/ready.d/init-floci.sh, so it runs once the emulator is up.

set -euo pipefail

AWS_REGION=ap-south-1
AWS_ACCOUNT=000000000000
MAX_RECEIVES=5

# The AWS CLI baked into the floci compat image defaults AWS_DEFAULT_REGION
# to us-east-1 regardless of the emulator's own FLOCI_DEFAULT_REGION — pin
# both region env vars so every `aws` call below lands in ap-south-1,
# matching FLOCI_DEFAULT_REGION/FLOCI_DEFAULT_ACCOUNT_ID on the container.
export AWS_DEFAULT_REGION="$AWS_REGION"
export AWS_REGION="$AWS_REGION"

# ────────────────────────────────────────────────────────────────────────
# Helpers
# ────────────────────────────────────────────────────────────────────────

topic_arn() { printf 'arn:aws:sns:%s:%s:%s' "$AWS_REGION" "$AWS_ACCOUNT" "$1"; }
queue_arn() { printf 'arn:aws:sqs:%s:%s:%s' "$AWS_REGION" "$AWS_ACCOUNT" "$1"; }

# create_queue_with_dlq <base-queue-name>
# Creates <base>-dlq then <base> with RedrivePolicy → <base>-dlq (max 5).
# Uses the JSON form of --attributes via a tempfile because the shorthand
# parser chokes on inline JSON values.
create_queue_with_dlq() {
  local queue="$1"
  local dlq="${queue}-dlq"

  aws sqs create-queue --queue-name "$dlq" >/dev/null
  local dlq_arn
  dlq_arn=$(queue_arn "$dlq")

  local attrs
  attrs=$(mktemp)
  cat > "$attrs" <<EOF
{
  "RedrivePolicy": "{\"deadLetterTargetArn\":\"${dlq_arn}\",\"maxReceiveCount\":\"${MAX_RECEIVES}\"}"
}
EOF
  aws sqs create-queue --queue-name "$queue" --attributes "file://$attrs" >/dev/null
  rm -f "$attrs"
}

# subscribe_queue <topic-name> <queue-name> [filter-policy-json]
# Creates an SNS→SQS subscription and applies a filter policy on the
# `EventType` MessageAttribute if provided.
subscribe_queue() {
  local topic="$1" queue="$2" filter="${3:-}"
  local t_arn q_arn
  t_arn=$(topic_arn "$topic")
  q_arn=$(queue_arn "$queue")

  local sub_arn
  sub_arn=$(aws sns subscribe \
    --topic-arn "$t_arn" \
    --protocol sqs \
    --notification-endpoint "$q_arn" \
    --attributes RawMessageDelivery=true \
    --query 'SubscriptionArn' --output text)

  if [ -n "$filter" ]; then
    local attrs
    attrs=$(mktemp)
    printf '%s' "$filter" > "$attrs"
    aws sns set-subscription-attributes \
      --subscription-arn "$sub_arn" \
      --attribute-name FilterPolicy \
      --attribute-value "file://$attrs" >/dev/null
    rm -f "$attrs"
  fi
}

# ────────────────────────────────────────────────────────────────────────
# SNS topic
# ────────────────────────────────────────────────────────────────────────

aws sns create-topic --name iam-catalog-events >/dev/null

# ────────────────────────────────────────────────────────────────────────
# SQS queues — one per downstream consumer (+ DLQ each)
# ────────────────────────────────────────────────────────────────────────

# iam-org-membership: clears om:departments immediately on receipt
create_queue_with_dlq catalog-orgm-q

# iam-group-mapping: clears gm:departments immediately on receipt
# (consumer not yet implemented — Gap-14; queue provisioned so local dev
# can observe the full fan-out without waiting for the consumer to ship)
create_queue_with_dlq catalog-groupmap-q

# ────────────────────────────────────────────────────────────────────────
# SNS→SQS subscriptions — DepartmentCatalogChanged events only
# ────────────────────────────────────────────────────────────────────────

# Filter policy matches the `EventType` MessageAttribute set by SNSEventNotifier
# (internal/adapter/outbound/events/sns_notifier.go).
subscribe_queue iam-catalog-events catalog-orgm-q \
  '{"EventType": ["DepartmentCatalogChanged"]}'

subscribe_queue iam-catalog-events catalog-groupmap-q \
  '{"EventType": ["DepartmentCatalogChanged"]}'

# ────────────────────────────────────────────────────────────────────────
# Summary
# ────────────────────────────────────────────────────────────────────────

topic_count=$(aws sns list-topics --query 'length(Topics)' --output text)
queue_count=$(aws sqs list-queues --query 'length(QueueUrls)' --output text)
sub_count=$(aws sns list-subscriptions --query 'length(Subscriptions)' --output text)

echo "Floci init complete."
echo "  SNS topics:        ${topic_count} (expected 1)"
echo "  SQS queues+DLQs:   ${queue_count} (expected 4 = 2 pairs)"
echo "  SNS subscriptions: ${sub_count} (expected 2)"
