#!/usr/bin/env bash
# ============================================================
# test.sh — Script testing untuk sample-order-service + nginx
# ============================================================
# Usage:
#   chmod +x test.sh
#   ./test.sh                    # test ke localhost:80 (via nginx)
#   PORT=8080 ./test.sh          # bypass nginx, langsung ke Go
# ============================================================

BASE="http://localhost:${PORT:-80}"
SEP="──────────────────────────────────────────"

ok()  { echo -e "\e[32m✅ $1\e[0m"; }
err() { echo -e "\e[31m❌ $1\e[0m"; }
hdr() { echo -e "\n\e[1;34m${SEP}\n $1\n${SEP}\e[0m"; }

check_jq() {
  if ! command -v jq &>/dev/null; then
    echo "jq tidak ditemukan, output raw JSON"
    alias pp="cat"
  else
    alias pp="jq ."
  fi
}
check_jq

# ── 1. Health Check ───────────────────────────────────────────────────────────
hdr "1. Health Check (via nginx → app)"
RESP=$(curl -s -w "\n%{http_code}" "$BASE/health")
BODY=$(echo "$RESP" | head -1)
CODE=$(echo "$RESP" | tail -1)
echo "$BODY" | python3 -m json.tool 2>/dev/null || echo "$BODY"
[ "$CODE" = "200" ] && ok "Health OK ($CODE)" || err "Health FAILED ($CODE)"

# ── 2. List Products ──────────────────────────────────────────────────────────
hdr "2. List Products"
curl -s "$BASE/products" | python3 -m json.tool

# ── 3. Get Product (valid) ────────────────────────────────────────────────────
hdr "3. Get Product P001 (valid)"
curl -s "$BASE/products/P001" | python3 -m json.tool

# ── 4. Get Product (tidak ada — generate error span) ─────────────────────────
hdr "4. Get Product P999 (404 — akan generate error span di Dynatrace)"
RESP=$(curl -s -w "\n%{http_code}" "$BASE/products/P999")
BODY=$(echo "$RESP" | head -1)
CODE=$(echo "$RESP" | tail -1)
echo "$BODY"
[ "$CODE" = "404" ] && ok "Expect 404 ($CODE)" || err "Unexpected ($CODE)"

# ── 5. Create Order — Gold Customer ───────────────────────────────────────────
hdr "5. Create Order — Gold Customer, Credit Card"
echo "Request attributes yang akan muncul di Dynatrace:"
echo "  enduser.id     = USR-GOLD-001"
echo "  customer.tier  = gold"
echo "  product.id     = P001"
echo "  payment.method = credit_card"
echo "  order.quantity = 2"
echo ""

ORDER_RESP=$(curl -s -X POST "$BASE/orders" \
  -H "Content-Type: application/json" \
  -d '{
    "customer_id":    "USR-GOLD-001",
    "customer_tier":  "gold",
    "product_id":     "P001",
    "quantity":       2,
    "payment_method": "credit_card"
  }')

echo "$ORDER_RESP" | python3 -m json.tool

ORDER_ID=$(echo "$ORDER_RESP" | python3 -c "import json,sys; d=json.load(sys.stdin); print(d.get('id',''))" 2>/dev/null)
if [ -n "$ORDER_ID" ]; then
  ok "Order created: $ORDER_ID"
else
  err "Order creation failed (mungkin kena 10% payment declined — coba lagi)"
fi

# ── 6. Create Order — Silver Customer, E-wallet ───────────────────────────────
hdr "6. Create Order — Silver Customer, E-wallet"
curl -s -X POST "$BASE/orders" \
  -H "Content-Type: application/json" \
  -d '{
    "customer_id":    "USR-SILVER-002",
    "customer_tier":  "silver",
    "product_id":     "P002",
    "quantity":       3,
    "payment_method": "ewallet"
  }' | python3 -m json.tool

# ── 7. Get Order ──────────────────────────────────────────────────────────────
if [ -n "$ORDER_ID" ]; then
  hdr "7. Get Order $ORDER_ID"
  curl -s "$BASE/orders/$ORDER_ID" | python3 -m json.tool
fi

# ── 8. Get Order (tidak ada) ──────────────────────────────────────────────────
hdr "8. Get Order ORD-000000 (404 — error span)"
curl -s "$BASE/orders/ORD-000000" | python3 -m json.tool

# ── 9. Load Burst (untuk pola traffic di Dynatrace) ───────────────────────────
hdr "9. Load Burst — 15 requests campuran"
TIERS=("bronze" "silver" "gold")
PAYMENTS=("credit_card" "bank_transfer" "ewallet")
PRODUCTS=("P001" "P002" "P003" "P004")

for i in $(seq 1 15); do
  TIER=${TIERS[$((RANDOM % 3))]}
  PAY=${PAYMENTS[$((RANDOM % 3))]}
  PROD=${PRODUCTS[$((RANDOM % 4))]}
  QTY=$((RANDOM % 3 + 1))

  curl -s -X POST "$BASE/orders" \
    -H "Content-Type: application/json" \
    -d "{\"customer_id\":\"USR-${i}\",\"customer_tier\":\"${TIER}\",\"product_id\":\"${PROD}\",\"quantity\":${QTY},\"payment_method\":\"${PAY}\"}" \
    > /dev/null &
done
wait
ok "Load burst selesai (15 requests)"

echo ""
echo "══════════════════════════════════════════════════════"
echo "✅ Testing selesai!"
echo ""
echo "Traffic path: Client → nginx:80 → app:8080 → postgres:5432"
echo ""
echo "Cek di Dynatrace:"
echo "  1. Services → sample-order-service"
echo "  2. Distributed Traces → filter by service"
echo "  3. Request Attributes → lihat customer.tier, payment.method, dll."
echo "══════════════════════════════════════════════════════"
