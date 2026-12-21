# gollm

## What is `gollm`?

gollm is a simple tool that connects your terminal to powerful AI models like OpenAI's ChatGPT, Google's Gemini, Anthropic's Claude, Perplexity, Cerebras, and DeepSeek

## Why use `gollm`?

- Quick answers: Get fast responses to your questions or prompts
- Convenience: Interact with AI without leaving your terminal
- Scripting: Integrate AI capabilities into your shell workflows or scripts

## Interactive functionality

Use the `-i` flag for multi-turn conversations with a single model:

- `gollm -i` - Interactive chat (auto-selects provider: Claude > ChatGPT > DeepSeek > Gemini > Perplexity > Cerebras)
- `gollm -i -c` - Interactive chat with ChatGPT
- `gollm -i -g` - Interactive chat with Gemini
- `gollm -i -f` - Interactive chat with Cerebras
- `gollm -i -s` - Interactive chat with Claude
- `gollm -i -p` - Interactive chat with Perplexity
- `gollm -i -d` - Interactive chat with DeepSeek
- `gollm -i -m openai/gpt-5.4` - Interactive chat with a specific model (see `-m` under Usage)
- `gollm -i -m openrouter/openai/gpt-4o-mini` - Interactive chat with a model gollm has no client for, through LLM Proxy
- `gollm -i -x -c` - Interactive chat with ChatGPT, bypassing LLM Proxy
- `OPENAI_BASE_URL="http://localhost:8080/v1" gollm -i -m my-model` - Interactive chat against a custom OpenAI-compatible endpoint (`/model` queries `/v1/models` live)

![Interactive mode screenshot](./doc/gollm_interactive_screen.png)

### Input

Interactive mode supports multiline input with history and line editing:

| Key | Action |
|-----|--------|
| `Enter` | Add a new line (continue typing), or submit if input is a command |
| `Ctrl+D` | Send message to model |
| `Ctrl+C` | Cancel current input |
| `Up` / `Down` | Cycle through input history |
| `Left` / `Right` | Move cursor within input |
| `Home` / `End` | Jump to start/end of current line |
| `Ctrl+A` / `Ctrl+E` | Jump to start/end of current line |
| `Ctrl+W` | Delete word backward |
| `Ctrl+U` | Clear from cursor to start of line |
| `Delete` | Delete character at cursor |

Note: Slash commands (`/exit`, `/help`, etc.) and a bare `exit` submit immediately on Enter.

**Troubleshooting:** If your terminal appears corrupted after exiting (garbled text, no echo), run `reset` or `stty sane` to restore it.

### Interactive commands

Once in interactive mode, you can use these commands:

| Command | Description |
|---------|-------------|
| `/help` | Show available commands |
| `/exit`, `/quit` or `exit` | End the session |
| `/memory` | Toggle memory mode (on by default; when off, only the current message is sent to the model) |
| `/model` | List available models for current provider (a model given with `-m` that gollm has no client for has no list: restart with another `-m` to change it) |
| `/model <number>` | Switch to a different model (e.g., `/model 2`) |
| `/provider` | List available providers (shows which have API keys configured; when the session started on a `-m` pass-through model, that model is listed too, so you can switch back to it) |
| `/provider <number>` | Switch to a different provider (e.g., `/provider 3`) |
| `/cite` | Toggle citation display in Perplexity responses (on by default) |
| `/save` | Save conversation to a markdown file (prompts for filename) |

Note: Interactive mode requires a single model. A spinner is shown while waiting for model responses.

## Building / downloading

### Build locally

- Simply clone the repo and run `make build`; note that for this to work you will need a recent version of the Go programming language installed, see `go.mod` for required version

### Download from Github

In the top right of the Github repo at <https://github.com/algrt-hm/gollm> you will be able to see `Releases`, like this:

![Releases screenshot](./doc/ScreenshotReleases.png)

which when clicked will take you to a page where you can download the binary. Alternatively you can use this link: <https://github.com/algrt-hm/gollm/releases>

#### `$PATH`

Once you have obtained the binary for your operating system and architecture, you will most likely want to move or copy the binary name to `gollm` in a location specified within your `$PATH` variable.

## Non-interactive usage

You run the `gollm` command followed by your question or instruction. For example:

```sh
gollm "Please tell me a little about yourself"
```

The prompt will be sent to any LLMs you have API keys set up for and the responses will be printed as they come back.

Or you can send text from another command to gollm:

```sh
cat my_document.txt | gollm "Summarize this text"
```

By way of a more advanced example:

```sh
(printf "Please generate a commit message based on this diff\n\n---\n\n"; git status -v) | gollm -r -c
```

(Note: You'll need to set it up first, which involves getting API keys from the AI providers.)

If you only want to use one provider, you can specify that with flags (`-c` for ChatGPT, `-s` for Claude, and so on; see Usage below), and `-m provider/model` picks a specific model:

```sh
gollm -m openai/gpt-5.4 "Please tell me a little about yourself"
gollm -m anthropic/claude-sonnet-5 -m deepseek/deepseek-v4-flash "Compare notes"
gollm -m openrouter/openai/gpt-4o-mini "Please tell me a little about yourself"
```

The prefix is the provider: the LLM Proxy names (`openai`, `anthropic`, `gemini`, `cerebras`, `perplexity`, `deepseek`) or gollm's own (`chatgpt`, `claude`, …), in any case. `-m` can be repeated for different providers, but only one model per provider per run. A model that isn't in gollm's list is still sent, with a note on stderr. Any other prefix (`openrouter/…` in the last example) is sent to LLM Proxy as given, so it needs `LLM_PROXY_URL` set and the proxy running; without it gollm says why it stopped.

### Custom OpenAI-compatible endpoints

Set `OPENAI_BASE_URL` to target any OpenAI-compatible server (e.g. `llama-swap`, `llama.cpp`, vLLM, Ollama, LM Studio) for a run. It automatically bypasses `LLM_PROXY_URL`, targets only that endpoint, uses SSE streaming with an `X-Session-Id` header, and never forwards `OPENAI_API_KEY` (set `OPENAI_CUSTOM_API_KEY` if the custom endpoint needs a Bearer token). Pass the server's model ID directly with `-m`, or set `OPENAI_MODEL` as the default (if neither is given and the server advertises a single model on `/models`, gollm picks it automatically):

```sh
OPENAI_BASE_URL="http://localhost:8080/v1" gollm -lc
OPENAI_BASE_URL="http://localhost:8080/v1" gollm -m llm_auto-big "Please tell me a little about yourself"
OPENAI_BASE_URL="http://localhost:8080/v1" OPENAI_MODEL="llm_auto-big" gollm -i
```

I use an expanded version of the above to auto-generate git commit messages which I then copy and paste:

```bash
f-commit-pls () {
        (
                printf "Please generate a commit message based on this diff. The format should be a single sentence followed by more detail in bullet points. Please do not use markdown apart from bullet points. Please do not use any formatting except backticks and bullet points which are fine. The end of a bullet point should not have a full-stop (period) at the end. The end of the title of the commit should not have a full-stop (period) at the end.\n\n---\n\n"
                git status -v
        ) | gollm -r -c
}
```

## Usage

```
gollm [options] [model]

options:
-h	show (this) help
-v	show version
-i	interactive chat mode (requires single model, auto-selects first available)
-x	bypass LLM Proxy (proxy is used automatically when LLM_PROXY_URL is set)
-lg	list Gemini models
-lc	list OpenAI models
-la	list Anthropic models
-t	test API keys (shown masked, last four characters only)
-r	raw mode: print only the response, as plain unrendered markdown (for scripts and pipes; one model, auto-selected like -i)
-e	effort	reasoning effort: none, minimal, low, medium, high or xhigh (sent as reasoning_effort on
	OpenAI-protocol requests: ChatGPT, Cerebras, DeepSeek, OPENAI_BASE_URL, and every model through LLM Proxy)

model:
-c	use ChatGPT
-g	use Gemini
-f	use Cerebras
-p	use Perplexity
-s	use Claude
-d	use DeepSeek
-m	provider/model	use a specific model, e.g. -m openai/gpt-6.2-sol (repeatable, one model per provider)
	(providers: openai or chatgpt, anthropic or claude, gemini, cerebras, perplexity, deepseek;
	any other, e.g. openrouter/openai/gpt-4o, goes through LLM Proxy as given;
	with OPENAI_BASE_URL set, pass the endpoint's model ID directly, e.g. -m my-model)

API keys should be set using the environment variables below:

# For Perplexity
export PERPLEXITY_API_KEY="your Perplexity API key here"

# For ChatGPT
export OPENAI_API_KEY="your OpenAI API key here"

# For Gemini
export GEMINI_API_KEY="your Gemini API key here"

# For Cerebras
export CEREBRAS_API_KEY="your Cerebras API key here"

# For Claude
export ANTHROPIC_API_KEY="your Anthropic API key here"

# For DeepSeek
export DEEPSEEK_API_KEY="your DeepSeek API key here"

# For LLM Proxy (proxy enabled automatically when set, -x to bypass)
export LLM_PROXY_URL="http://localhost:8000/v1"

Custom OpenAI-compatible endpoint (set per command rather than exporting, as OPENAI_BASE_URL bypasses LLM Proxy and refuses other providers):

# Route this run to a custom endpoint (API key optional)
OPENAI_BASE_URL="http://localhost:8080/v1" gollm -m my-model "prompt"
# Optional: OPENAI_MODEL="your-model-name" (default model, overridden by -m)
# Optional: OPENAI_CUSTOM_API_KEY="your-token" (Bearer token if required; OPENAI_API_KEY is never sent there)

Setup:
- You already have PERPLEXITY_API_KEY set
- You already have OPENAI_API_KEY set
- You already have GEMINI_API_KEY set
- You already have CEREBRAS_API_KEY set
- You already have ANTHROPIC_API_KEY set
- You already have DEEPSEEK_API_KEY set
- You already have LLM_PROXY_URL set
- You are connected to the internet
- We're ready to rumble :)

Default models:
- Perplexity: sonar-pro
- ChatGPT: gpt-6.2-sol
- Gemini: models/gemini-3.1-pro-preview
- Cerebras: inkling-2-small
- Claude: claude-opus-5-5
- DeepSeek: deepseek-v4-pro
```

## More bits

**Go**

For installation of latest go on Ubuntu see: https://algrt.hm/2024-09-29-recent-go-on-popos/

**Gemini**

- For GEMINI_API_KEY see: https://aistudio.google.com/app/plan_information
- For usage of the API see: https://console.cloud.google.com/apis/api/generativelanguage.googleapis.com/metrics

## FAQs

*The output colours are wrong (e.g. unreadable text under tmux)?*

gollm picks a dark or light colour scheme by asking the terminal for its background colour. Inside tmux or screen that query isn't possible, so it falls back to the `COLORFGBG` variable that iTerm2 and others set, treating ANSI slots 0-6 and 8 as dark (the same rule Vim uses, which handles Solarized). To force a scheme, set `GLAMOUR_STYLE` to `dark`, `light`, `notty`, `dracula`, `tokyo-night`, or a path to a [glamour](https://github.com/charmbracelet/glamour) style JSON file.

*How do I set environment variables in Windows?*

To make environment variables persist across sessions:

1. Open System Properties:
	* Press <kbd>Win</kbd> + <kbd>R</kbd>, type `sysdm.cpl`, and press Enter.
	* Go to the Advanced tab.
	* Click on Environment Variables...
2. Add/Edit Variables:
	* Under "User variables" (for your account) or "System variables" (for all users), click New..., enter a name and value, then click OK.
	* To edit an existing variable, select it and click Edit...
3. Apply Changes:
	* Click OK on all dialogs to apply changes.
