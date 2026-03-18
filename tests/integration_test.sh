#!/bin/bash
set -e

BASE_URL="${BASE_URL:-http://localhost:8080}"
PASS=0
FAIL=0
TOTAL=0

# Colors
GREEN='\033[0;32m'
RED='\033[0;31m'
YELLOW='\033[1;33m'
NC='\033[0m'

log_test() {
    TOTAL=$((TOTAL + 1))
    echo -e "\n${YELLOW}[$TOTAL] $1${NC}"
}

assert_status() {
    local expected=$1
    local actual=$2
    local test_name=$3
    if [ "$actual" -eq "$expected" ]; then
        echo -e "${GREEN}  PASS${NC} - HTTP $actual (expected $expected)"
        PASS=$((PASS + 1))
    else
        echo -e "${RED}  FAIL${NC} - HTTP $actual (expected $expected) - $test_name"
        FAIL=$((FAIL + 1))
    fi
}

assert_contains() {
    local body="$1"
    local expected="$2"
    local test_name="$3"
    if echo "$body" | grep -q "$expected"; then
        echo -e "${GREEN}  PASS${NC} - body contains '$expected'"
        PASS=$((PASS + 1))
    else
        echo -e "${RED}  FAIL${NC} - body missing '$expected' - $test_name"
        echo "  Body: $body"
        FAIL=$((FAIL + 1))
    fi
    TOTAL=$((TOTAL + 1))
}

assert_not_contains() {
    local body="$1"
    local expected="$2"
    local test_name="$3"
    if echo "$body" | grep -q "$expected"; then
        echo -e "${RED}  FAIL${NC} - body should not contain '$expected' - $test_name"
        echo "  Body: $body"
        FAIL=$((FAIL + 1))
    else
        echo -e "${GREEN}  PASS${NC} - body does not contain '$expected'"
        PASS=$((PASS + 1))
    fi
    TOTAL=$((TOTAL + 1))
}

assert_json_field() {
    local body="$1"
    local field="$2"
    local expected="$3"
    local test_name="$4"
    # Simple extraction using grep + sed
    local actual
    actual=$(echo "$body" | grep -o "\"$field\":[^,}]*" | head -1 | sed "s/\"$field\"://;s/\"//g;s/ //g")
    if [ "$actual" = "$expected" ]; then
        echo -e "${GREEN}  PASS${NC} - $field = $expected"
        PASS=$((PASS + 1))
    else
        echo -e "${RED}  FAIL${NC} - $field: got '$actual', expected '$expected' - $test_name"
        FAIL=$((FAIL + 1))
    fi
    TOTAL=$((TOTAL + 1))
}

echo "=========================================="
echo " Flight Booking Integration Tests"
echo "=========================================="
echo "Base URL: $BASE_URL"
echo ""

# Wait for services to be ready
echo "Waiting for services..."
for i in $(seq 1 30); do
    if curl -s "$BASE_URL/flights?origin=SVO&destination=LED" > /dev/null 2>&1; then
        echo "Services are ready!"
        break
    fi
    if [ "$i" -eq 30 ]; then
        echo -e "${RED}ERROR: Services not ready after 60s${NC}"
        exit 1
    fi
    sleep 2
done

# ============================================================
# TEST 1: Search flights
# ============================================================
log_test "Search flights SVO -> LED on 2026-04-01"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/flights?origin=SVO&destination=LED&date=2026-04-01")
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 200 "$HTTP_CODE" "search flights"
assert_contains "$BODY" "SU1234" "search should return SU1234"
assert_contains "$BODY" "SVO" "search should contain SVO"
assert_contains "$BODY" "LED" "search should contain LED"

# ============================================================
# TEST 2: Search flights without date
# ============================================================
log_test "Search flights SVO -> LED without date"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/flights?origin=SVO&destination=LED")
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 200 "$HTTP_CODE" "search without date"
assert_contains "$BODY" "SU1234" "should return flights without date filter"

# ============================================================
# TEST 3: Search flights - missing params
# ============================================================
log_test "Search flights - missing parameters"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/flights?origin=SVO")
HTTP_CODE=$(echo "$RESP" | tail -1)
assert_status 400 "$HTTP_CODE" "missing destination should return 400"

# ============================================================
# TEST 4: Search flights - no results
# ============================================================
log_test "Search flights - no matching route"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/flights?origin=XXX&destination=YYY")
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 200 "$HTTP_CODE" "no results should still return 200"
# Should return empty array
assert_contains "$BODY" "\[\]" "empty route should return empty array"

# ============================================================
# TEST 5: Get flight by ID
# ============================================================
log_test "Get flight by ID (flight 1)"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/flights/1")
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 200 "$HTTP_CODE" "get flight 1"
assert_contains "$BODY" "SU1234" "flight 1 should be SU1234"
assert_contains "$BODY" "5500" "price should be 5500"

# ============================================================
# TEST 6: Get flight - not found
# ============================================================
log_test "Get flight - non-existent ID"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/flights/99999")
HTTP_CODE=$(echo "$RESP" | tail -1)
assert_status 404 "$HTTP_CODE" "non-existent flight should return 404"

# ============================================================
# TEST 7: Get flight - invalid ID
# ============================================================
log_test "Get flight - invalid ID"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/flights/abc")
HTTP_CODE=$(echo "$RESP" | tail -1)
assert_status 400 "$HTTP_CODE" "invalid flight ID should return 400"

# ============================================================
# TEST 8: Create booking
# ============================================================
log_test "Create booking - 2 seats on flight 1"
RESP=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/bookings" \
    -H "Content-Type: application/json" \
    -d '{"user_id":"testuser1","flight_id":1,"passenger_name":"Ivanov Ivan","passenger_email":"ivan@test.com","seat_count":2}')
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 201 "$HTTP_CODE" "create booking"
assert_contains "$BODY" "CONFIRMED" "booking status should be CONFIRMED"
assert_contains "$BODY" "testuser1" "user_id should match"
assert_contains "$BODY" "11000" "total_price should be 2 * 5500 = 11000"

# Extract booking ID for later tests
BOOKING_ID=$(echo "$BODY" | grep -o '"id":"[^"]*"' | head -1 | sed 's/"id":"//;s/"//')
echo "  Created booking: $BOOKING_ID"

# ============================================================
# TEST 9: Verify seats decreased
# ============================================================
log_test "Verify available seats decreased after booking"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/flights/1")
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 200 "$HTTP_CODE" "get flight after booking"
assert_contains "$BODY" "178" "available seats should be 180-2=178"

# ============================================================
# TEST 10: Get booking by ID
# ============================================================
log_test "Get booking by ID"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/bookings/$BOOKING_ID")
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 200 "$HTTP_CODE" "get booking"
assert_contains "$BODY" "CONFIRMED" "should be CONFIRMED"
assert_contains "$BODY" "Ivanov Ivan" "passenger name should match"

# ============================================================
# TEST 11: Get booking - not found
# ============================================================
log_test "Get booking - non-existent ID"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/bookings/00000000-0000-0000-0000-000000000000")
HTTP_CODE=$(echo "$RESP" | tail -1)
assert_status 404 "$HTTP_CODE" "non-existent booking should return 404"

# ============================================================
# TEST 12: List bookings by user
# ============================================================
log_test "List bookings for testuser1"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/bookings?user_id=testuser1")
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 200 "$HTTP_CODE" "list bookings"
assert_contains "$BODY" "$BOOKING_ID" "should contain the created booking"

# ============================================================
# TEST 13: List bookings - empty
# ============================================================
log_test "List bookings - no bookings for user"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/bookings?user_id=nonexistent")
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 200 "$HTTP_CODE" "empty list should return 200"
assert_contains "$BODY" "\[\]" "should return empty array"

# ============================================================
# TEST 14: List bookings - missing user_id
# ============================================================
log_test "List bookings - missing user_id"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/bookings?user_id=")
HTTP_CODE=$(echo "$RESP" | tail -1)
assert_status 400 "$HTTP_CODE" "missing user_id should return 400"

# ============================================================
# TEST 15: Create booking - invalid request
# ============================================================
log_test "Create booking - missing fields"
RESP=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/bookings" \
    -H "Content-Type: application/json" \
    -d '{"user_id":"testuser1"}')
HTTP_CODE=$(echo "$RESP" | tail -1)
assert_status 400 "$HTTP_CODE" "missing fields should return 400"

# ============================================================
# TEST 16: Create booking - non-existent flight
# ============================================================
log_test "Create booking - non-existent flight"
RESP=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/bookings" \
    -H "Content-Type: application/json" \
    -d '{"user_id":"testuser1","flight_id":99999,"passenger_name":"Test","passenger_email":"test@test.com","seat_count":1}')
HTTP_CODE=$(echo "$RESP" | tail -1)
assert_status 404 "$HTTP_CODE" "non-existent flight should return 404"

# ============================================================
# TEST 17: Cancel booking
# ============================================================
log_test "Cancel booking"
RESP=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/bookings/$BOOKING_ID/cancel")
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 200 "$HTTP_CODE" "cancel booking"
assert_contains "$BODY" "CANCELLED" "status should be CANCELLED"

# ============================================================
# TEST 18: Verify seats returned after cancellation
# ============================================================
log_test "Verify available seats restored after cancellation"
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/flights/1")
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 200 "$HTTP_CODE" "get flight after cancellation"
assert_contains "$BODY" "180" "available seats should be back to 180"

# ============================================================
# TEST 19: Cancel already cancelled booking
# ============================================================
log_test "Cancel already cancelled booking"
RESP=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/bookings/$BOOKING_ID/cancel")
HTTP_CODE=$(echo "$RESP" | tail -1)
assert_status 409 "$HTTP_CODE" "re-cancel should return 409 conflict"

# ============================================================
# TEST 20: Book all seats, then try overbooking
# ============================================================
log_test "Overbooking test - book all seats on flight 4 (DP405, 189 seats)"
# Book all 189 seats
RESP=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/bookings" \
    -H "Content-Type: application/json" \
    -d '{"user_id":"testuser2","flight_id":4,"passenger_name":"Bulk Booker","passenger_email":"bulk@test.com","seat_count":189}')
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 201 "$HTTP_CODE" "book all 189 seats"
BULK_BOOKING_ID=$(echo "$BODY" | grep -o '"id":"[^"]*"' | head -1 | sed 's/"id":"//;s/"//')

log_test "Overbooking test - try to book 1 more seat on full flight"
RESP=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/bookings" \
    -H "Content-Type: application/json" \
    -d '{"user_id":"testuser3","flight_id":4,"passenger_name":"Late Booker","passenger_email":"late@test.com","seat_count":1}')
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 409 "$HTTP_CODE" "overbooking should return 409 (RESOURCE_EXHAUSTED)"
assert_contains "$BODY" "not enough seats" "error should mention seats"

# Clean up: cancel bulk booking
curl -s -X POST "$BASE_URL/bookings/$BULK_BOOKING_ID/cancel" > /dev/null

# ============================================================
# TEST 21: Create second booking (price snapshot test)
# ============================================================
log_test "Price snapshot test - total_price = seat_count * price"
RESP=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/bookings" \
    -H "Content-Type: application/json" \
    -d '{"user_id":"testuser4","flight_id":3,"passenger_name":"Price Test","passenger_email":"price@test.com","seat_count":3}')
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 201 "$HTTP_CODE" "create booking on S72001"
# S72001 price is 4800, 3 seats = 14400
assert_contains "$BODY" "14400" "total_price should be 3 * 4800 = 14400"
PRICE_BOOKING_ID=$(echo "$BODY" | grep -o '"id":"[^"]*"' | head -1 | sed 's/"id":"//;s/"//')
# Clean up
curl -s -X POST "$BASE_URL/bookings/$PRICE_BOOKING_ID/cancel" > /dev/null

# ============================================================
# TEST 22: Search caching test (second call should be faster / cached)
# ============================================================
log_test "Cache test - second search should hit cache"
# First call (populates cache)
curl -s "$BASE_URL/flights?origin=SVO&destination=AER&date=2026-04-02" > /dev/null
# Second call (should hit cache - we check logs separately, just verify it still works)
RESP=$(curl -s -w "\n%{http_code}" "$BASE_URL/flights?origin=SVO&destination=AER&date=2026-04-02")
HTTP_CODE=$(echo "$RESP" | tail -1)
BODY=$(echo "$RESP" | sed '$d')
assert_status 200 "$HTTP_CODE" "cached search"
assert_contains "$BODY" "SU1500" "cached result should contain SU1500"
assert_contains "$BODY" "N4101" "cached result should contain N4101"

# ============================================================
# TEST 23: Cancel non-existent booking
# ============================================================
log_test "Cancel non-existent booking"
RESP=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/bookings/00000000-0000-0000-0000-000000000000/cancel")
HTTP_CODE=$(echo "$RESP" | tail -1)
assert_status 404 "$HTTP_CODE" "cancel non-existent booking should return 404"

# ============================================================
# TEST 24: Create booking with invalid JSON
# ============================================================
log_test "Create booking - invalid JSON"
RESP=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/bookings" \
    -H "Content-Type: application/json" \
    -d 'not json')
HTTP_CODE=$(echo "$RESP" | tail -1)
assert_status 400 "$HTTP_CODE" "invalid JSON should return 400"

# ============================================================
# SUMMARY
# ============================================================
echo ""
echo "=========================================="
echo " Test Results"
echo "=========================================="
echo -e " Total assertions: $TOTAL"
echo -e " ${GREEN}Passed: $PASS${NC}"
echo -e " ${RED}Failed: $FAIL${NC}"
echo "=========================================="

if [ "$FAIL" -gt 0 ]; then
    exit 1
fi
echo -e "\n${GREEN}All tests passed!${NC}"
