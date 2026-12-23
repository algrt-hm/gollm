#!/bin/bash
# Test all models via LLM Proxy with a simple prompt
# Usage: ./test-llm-proxy.sh [path-to-gollm-binary]
# Requires a running LLM Proxy (default: http://localhost:8000/v1)

GOLLM="${1:-./gollm}" # as made by "make build"
PROMPT="Reply with just the word 'pong'"

# gollm calls the providers directly when the proxy is down, which would pass here
if ! "$GOLLM" --dry-run -r -o "$PROMPT" </dev/null 2>&1 | grep -q "^Route: LLM Proxy"; then
    echo "LLM Proxy is not answering, so there is nothing to test (see $GOLLM --doctor)"
    exit 1
fi

echo "Testing LLM Proxy with binary: $GOLLM"
echo "========================================"

test_proxy_model() {
    local name="$1"
    local flag="$2"

    echo -n "Testing $name via proxy... "
    # the whole word, from a run that succeeded: an error can contain "pong" too
    if output=$("$GOLLM" -r "$flag" "$PROMPT" 2>&1) && echo "$output" | grep -qiw "pong"; then
        echo "PASS"
        return 0
    else
        echo "FAIL"
        echo "  Output: $output"
        return 1
    fi
}

test_proxy_model "ChatGPT" "-o"
test_proxy_model "Gemini" "-g"
test_proxy_model "Cerebras" "-c"
test_proxy_model "Claude" "-a"
test_proxy_model "Perplexity" "-p"
test_proxy_model "DeepSeek" "-d"
test_proxy_model "Moonshot" "--moonshot"

echo "========================================"
echo "Done"
