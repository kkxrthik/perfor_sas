#!/usr/bin/env sh
set -eu

: "${PERTAAS_URL:?Set PERTAAS_URL, for example https://pertaas.example.com}"
: "${PERTAAS_TOKEN:?Set PERTAAS_TOKEN from a secure secret store}"
: "${TEST_CONFIG_ID:?Set TEST_CONFIG_ID to an owned saved configuration UUID}"

curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${PERTAAS_TOKEN}" \
  -H 'Content-Type: application/json' \
  -d "{\"test_config_id\":\"${TEST_CONFIG_ID}\",\"schedule_type\":\"DAILY\",\"start_at\":\"2027-01-12T09:00\",\"time_zone\":\"Asia/Kolkata\"}" \
  "${PERTAAS_URL%/}/api/schedules"
