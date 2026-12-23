#!/bin/bash
# Test all API endpoints with a simple prompt, calling each directly (-b bypasses LLM Proxy)
# Usage: ./test-apis.sh [path-to-gollm-binary]

GOLLM="${1:-./gollm}" # as made by "make build"
PROMPT="Reply with just the word 'OK'"

echo "Testing APIs with binary: $GOLLM"
echo "========================================"

test_api() {
    local name="$1"
    local flag="$2"

    echo -n "Testing $name... "
    # the whole word, from a run that succeeded: an error can contain "ok" too
    if output=$("$GOLLM" -b -r "$flag" "$PROMPT" 2>&1) && echo "$output" | grep -qiw "ok"; then
        echo "PASS"
        return 0
    else
        echo "FAIL"
        echo "  Output: $output"
        return 1
    fi
}

test_api "ChatGPT" "-o"
test_api "Gemini" "-g"
test_api "Cerebras" "-c"
test_api "Claude" "-a"
test_api "Perplexity" "-p"
test_api "DeepSeek" "-d"
test_api "Moonshot" "--moonshot"

echo "========================================"
echo "Done"
