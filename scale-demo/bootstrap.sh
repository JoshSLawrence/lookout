#!/usr/bin/env bash
# Signs in to the lookout-scale stack as the fake Platform operator (Avery)
# and makes, through the real API, what needs encrypted connection client
# secrets: the Organizations, the fake Entra tenants, Key Vault connections
# and the Mail connection. seed.sql then fills in the rest by SQL.
#
# Fake mode only: the client secrets below are the fake Graph's public ones.
set -euo pipefail

BASE=${BASE:-http://localhost:18600}
jar=$(mktemp)
trap 'rm -f "$jar"' EXIT

curl -fsS -L -c "$jar" -b "$jar" -o "$jar.page" "$BASE/api/v1/auth/login"
# The first identity on the fake sign-in page is Avery, the Platform operator.
link=$(grep -o 'href="[^"]*auth/callback[^"]*"' "$jar.page" | head -1 | sed 's/^href="//; s/"$//; s/&amp;/\&/g')
rm -f "$jar.page"
curl -fsS -c "$jar" -b "$jar" -o /dev/null "$link"
token=$(curl -fsS -b "$jar" "$BASE/api/v1/me" | sed -n 's/.*"csrfToken":"\([^"]*\)".*/\1/p')

api() { # method path [json]
	local out code
	out=$(mktemp)
	code=$(curl -sS -b "$jar" -X "$1" -H "X-Lookout-CSRF: $token" -H 'Content-Type: application/json' \
		${3:+--data "$3"} -o "$out" -w '%{http_code}' "$BASE$2")
	if [[ $code != 2* && $code != 409 ]]; then
		echo "$1 $2 answered $code: $(cat "$out")" >&2
		rm -f "$out"
		return 1
	fi
	echo "$1 $2 -> $code" >&2
	rm -f "$out"
}

api POST /api/v1/platform/organizations '{"name":"Contoso","slug":"contoso"}'
api POST /api/v1/platform/organizations '{"name":"Fabrikam Partners","slug":"fabrikam-partners"}'
api POST /api/v1/platform/organizations '{"name":"Northwind Labs","slug":"northwind-labs"}'

# The fake Entra tenants (server/internal/azure/fakegraph.go, FakeTenants).
reg() { # tenantId displayName clientId secret usersMaySignIn
	api POST /api/v1/orgs/contoso/entra-tenants \
		"{\"tenantId\":\"$1\",\"displayName\":\"$2\",\"clientId\":\"$3\",\"clientSecret\":\"$4\",\"usersMaySignIn\":$5}"
}
reg ec843c53-e1e9-48c9-92cf-65c23f43a754 "Contoso" 5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2 fake-contoso-connection-secret true
reg 2f6a9c1e-5b7d-4e3a-8c0f-9d1b2a3c4e5f "Fabrikam" 6c1d2e3f-4051-4b62-9c73-d8e9f0a1b2c3 fake-fabrikam-connection-secret false
reg 7c3e5a9d-2b4f-4d6e-a1c8-3f5b7d9e1a2c "Tailspin Toys" 7d2e3f40-5162-4c73-8d84-e9f0a1b2c3d4 fake-tailspin-connection-secret false
reg 4e8b2d6f-9a1c-4f3e-b7d5-0c2a6e8f1b3d "Contoso Customers (B2C)" 8e3f4051-6273-4d84-9e95-f0a1b2c3d4e5 fake-contoso-customers-connection-secret false

# Key Vault connections: the fake Key Vault accepts any.
kv() { # displayName tenantId clientId
	api POST /api/v1/orgs/contoso/key-vault-connections \
		"{\"displayName\":\"$1\",\"tenantId\":\"$2\",\"clientId\":\"$3\",\"clientSecret\":\"fake-kv-connection-secret\"}"
}
kv "Platform vault writer" 0a1b2c3d-0000-4000-8000-000000000001 1a1b2c3d-0000-4000-8000-000000000001
kv "Payments production vaults" 0a1b2c3d-0000-4000-8000-000000000002 1a1b2c3d-0000-4000-8000-000000000002
kv "Northwind subsidiary Key Vault writer for the EMEA data platform migration" 0a1b2c3d-0000-4000-8000-000000000003 1a1b2c3d-0000-4000-8000-000000000003
kv "Identity team" 0a1b2c3d-0000-4000-8000-000000000004 1a1b2c3d-0000-4000-8000-000000000004
kv "Legacy CRM vaults" 0a1b2c3d-0000-4000-8000-000000000005 1a1b2c3d-0000-4000-8000-000000000005
kv "Data platform (West Europe)" 0a1b2c3d-0000-4000-8000-000000000006 1a1b2c3d-0000-4000-8000-000000000006

api PUT /api/v1/orgs/contoso/mail-connection \
	'{"tenantId":"ec843c53-e1e9-48c9-92cf-65c23f43a754","clientId":"2a1b2c3d-0000-4000-8000-000000000001","senderMailbox":"lookout@contoso.example","clientSecret":"fake-mail-connection-secret"}'

echo "bootstrap done" >&2
