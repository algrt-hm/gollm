# gollm

## What is `gollm`?

gollm is a simple tool that connects your terminal to powerful AI models like OpenAI's ChatGPT, Google's Gemini, Anthropic's Claude, Perplexity, Cerebras, DeepSeek, and Moonshot's Kimi

## Why use `gollm`?

- Quick answers: Get fast responses to your questions or prompts
- Convenience: Interact with AI without leaving your terminal
- Scripting: Integrate AI capabilities into your shell workflows or scripts

## Interactive functionality

Use the `-i` flag for multi-turn conversations with a single model:

- `gollm -i` - Interactive chat (auto-selects provider: Claude > ChatGPT > DeepSeek > Moonshot > Gemini > Perplexity > Cerebras)
- `gollm -i -o` - Interactive chat with ChatGPT (or `gollm -i --openai`: each provider flag has a long form, and `--chatgpt` and `--claude` work too)
- `gollm -i -o "What is a monad?"` - Send a first message, then carry on the chat from the reply (the message goes last, after any options)
- `gollm -i -g` - Interactive chat with Gemini
- `gollm -i -c` - Interactive chat with Cerebras
- `gollm -i -a` - Interactive chat with Claude
- `gollm -i -p` - Interactive chat with Perplexity
- `gollm -i -d` - Interactive chat with DeepSeek
- `gollm -i --moonshot` - Interactive chat with Moonshot (Kimi)
- `gollm -i -m openai/gpt-5.4` - Interactive chat with a specific model (see `-m` under Usage)
- `gollm -i -m openrouter/openai/gpt-4o-mini` - Interactive chat with a model gollm has no client for, through LLM Proxy
- `gollm -i -b -o` - Interactive chat with ChatGPT, bypassing LLM Proxy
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
| `/new` | Start a new session (clear conversation history, and rotate `X-Session-Id` on custom endpoints) |
| `/retry` | Send the last message again, e.g. after an error, or after switching model with `/model`. If it was already answered, the new reply replaces the old one in the chat history |
| `/memory` | Toggle memory mode (on by default; when off, only the current message is sent to the model) |
| `/model` | List available models for current provider (a model given with `-m` that gollm has no client for has no list: restart with another `-m` to change it) |
| `/model <number>` | Switch to a different model (e.g., `/model 2`) |
| `/provider` | List available providers (shows which have API keys configured; when the session started on a `-m` pass-through model, that model is listed too, so you can switch back to it) |
| `/provider <number>` | Switch to a different provider (e.g., `/provider 3`) |
| `/thinking` | List the thinking levels the current model takes, with the one in use marked |
| `/thinking <level>` | Set the thinking level by number or name (e.g., `/thinking high`); `default` sends no level, so the model uses its own, shown in brackets where known, e.g. `default (medium)`. Starts at `-t` if given. Switching to a model that doesn't take the current level puts it back to `default`. Not available for Gemini, or for Claude and Perplexity without LLM Proxy |
| `/cite` | Toggle citation display in Perplexity responses (on by default) |
| `/save` | Save conversation to a markdown file (prompts for filename) |

Note: Interactive mode requires a single model. Replies are streamed: a spinner is shown until the first text arrives, then the rendered reply grows as the model writes it. A model that refuses to stream is asked again without streaming, and its reply appears in one piece. Through LLM Proxy, chat messages are never answered from its response cache, which only serves requests that aren't streamed. Under each reply is the time it took, the tokens out (the reply and any thinking) and in (your message with the chat history; `cached` is the part the provider read from its prompt cache, at a lower price), and the speed: tokens out over the whole wait, from sending to the last word. Lines are wrapped between words to the terminal width; code, tables and URLs are left whole. If a reply fails partway, what arrived stays on screen but isn't kept in the chat history; `/retry` sends the message again.

### Appearance

Markdown is shown in your terminal's own 16 colours. Set `NO_COLOR=1` for bold, italics and underlining only, or `GLAMOUR_STYLE` to use a [glamour](https://github.com/charmbracelet/glamour) style instead: a name (`dark`, `light`, `dracula`, ...) or the path of a style JSON file. This applies to one-off prompts too.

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

The prompt will be sent to every default provider you have an API key set up for, and the responses will be printed as they come back. Some providers are only called when you ask for them, by flag or with `-m`: the end of `gollm -h` (copied under Usage below) lists which.

Or you can send text from another command to gollm:

```sh
cat my_document.txt | gollm "Summarize this text"
```

By way of a more advanced example:

```sh
(printf "Please generate a commit message based on this diff\n\n---\n\n"; git status -v) | gollm -r -o
```

(Note: You'll need to set it up first, which involves getting API keys from the AI providers.)

If you only want to use one provider, you can specify that with flags (`-o` for ChatGPT, `-a` for Claude, and so on; see Usage below), and `-m provider/model` picks a specific model:

```sh
gollm -m openai/gpt-5.4 "Please tell me a little about yourself"
gollm -m anthropic/claude-sonnet-5 -m deepseek/deepseek-v4-flash "Compare notes"
gollm -m openrouter/openai/gpt-4o-mini "Please tell me a little about yourself"
```

The prefix is the provider: the LLM Proxy names (`openai`, `anthropic`, `gemini`, `cerebras`, `perplexity`, `deepseek`, `moonshot`) or gollm's own (`chatgpt`, `claude`, …), in any case. `-m` can be repeated for different providers, but only one model per provider per run. A model that isn't in gollm's list is still sent, with a note on stderr. Any other prefix (`openrouter/…` in the last example) is sent to LLM Proxy as given, so it needs `LLM_PROXY_URL` set and the proxy running; without it gollm says why it stopped.

### Dry run

Add `--dry-run` to see what a command would do without calling any model: the prompt (its first line and size, piped input included), the route (LLM Proxy, direct, or `OPENAI_BASE_URL`), each model it would call and the API key it would use, the reasoning effort and any provider that won't get it, and the providers skipped for want of a key:

```sh
cat my_document.txt | gollm --dry-run --thinking high "Summarize this text"
gollm --dry-run -i -m openrouter/openai/gpt-4o-mini
```

A dry run makes the same checks as the real run, and stops with the same message (and exit status) if one fails. The one request it sends is LLM Proxy's health check, because that check decides the route. It never asks a custom endpoint's `/models`. With `-i` it describes the chat, and the first message if one was given, without starting it, and with `-lg`, `-lo` or `-la` it says where the list would come from. With no prompt it reports that gollm would ask for one, rather than waiting for you to type it.

### Custom OpenAI-compatible endpoints

Set `OPENAI_BASE_URL` to target any OpenAI-compatible server (e.g. `llama-swap`, `llama.cpp`, vLLM, Ollama, LM Studio) for a run. It automatically bypasses `LLM_PROXY_URL`, targets only that endpoint, uses SSE streaming with an `X-Session-Id` header, and never forwards `OPENAI_API_KEY` (set `OPENAI_CUSTOM_API_KEY` if the custom endpoint needs a Bearer token). Pass the server's model ID directly with `-m`, or set `OPENAI_MODEL` as the default (if neither is given and the server advertises a single model on `/models`, gollm picks it automatically):

```sh
OPENAI_BASE_URL="http://localhost:8080/v1" gollm -lo
OPENAI_BASE_URL="http://localhost:8080/v1" gollm -m llm_auto-big "Please tell me a little about yourself"
OPENAI_BASE_URL="http://localhost:8080/v1" OPENAI_MODEL="llm_auto-big" gollm -i
```

I use an expanded version of the above to auto-generate git commit messages which I then copy and paste:

```bash
f-commit-pls () {
        (
                printf "Please generate a commit message based on this diff. The format should be a single sentence followed by more detail in bullet points. Please do not use markdown apart from bullet points. Please do not use any formatting except backticks and bullet points which are fine. The end of a bullet point should not have a full-stop (period) at the end. The end of the title of the commit should not have a full-stop (period) at the end.\n\n---\n\n"
                git status -v
        ) | gollm -r -o
}
```

## Usage

```
gollm [options] [model]

options:
-h, --help                  show (this) help
-v, --version               show version
-i, --interactive           interactive chat mode (requires single model, auto-selects first available); a prompt, if given, is sent as the first message
-b, --bypass                bypass LLM Proxy (proxy is used automatically when LLM_PROXY_URL is set)
-lg, --list-gemini          list Gemini models
-lo, --list-openai          list OpenAI models
-la, --list-anthropic       list Anthropic models
-r, --raw                   raw mode: print only the response, as plain unrendered markdown (for scripts and pipes; one model, auto-selected like -i)
-t, --thinking level        thinking level: none, minimal, low, medium, high, xhigh or max (sent as reasoning_effort on
                            OpenAI-protocol requests: ChatGPT, Cerebras, DeepSeek, Moonshot, OPENAI_BASE_URL, and every model through LLM Proxy)
--dry-run                   show which models would be called, by which route and with what prompt, but call none
--api-keys                  show your API keys (masked, last four characters only)
--doctor                    check your setup: API keys, LLM Proxy, internet connection, and how to use a custom endpoint

model:
-o, --openai                use ChatGPT
-g, --gemini                use Gemini (not called unless asked for, here or with -m)
-c, --cerebras              use Cerebras
-p, --perplexity            use Perplexity (not called unless asked for, here or with -m)
-a, --anthropic             use Claude
-d, --deepseek              use DeepSeek
--moonshot                  use Moonshot (Kimi)
-m, --model provider/model  use a specific model, e.g. -m openai/gpt-6.2-sol (repeatable, one model per provider)
                            (providers: openai or chatgpt, anthropic or claude, gemini, cerebras, perplexity, deepseek, moonshot;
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

# For Moonshot (Kimi)
export MOONSHOT_API_KEY="your Moonshot API key here"

# For LLM Proxy (proxy enabled automatically when set, -b to bypass)
export LLM_PROXY_URL="http://localhost:8000/v1"

Default models:
- ChatGPT: gpt-6.2-sol
- Cerebras: inkling-2-small
- Claude: claude-opus-5-6
- DeepSeek: deepseek-v4-pro
- Moonshot: kimi-k3.1-pro

Only when asked for (-g, -p or -m):
- Gemini: models/gemini-3.1-pro-preview
- Perplexity: sonar-pro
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
