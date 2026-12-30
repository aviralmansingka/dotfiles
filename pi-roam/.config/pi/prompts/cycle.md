---
description: Switch to the next available Pi model at high thinking
---
Switch this session to the next model. Use Code Mode. Read the current session configuration
and `pi__providers__model_provider__models` in parallel. Only select from these pairs in order:

1. OpenAI / gpt-6.3-astra
2. Claude Code / claude-opus-5-5
3. OpenAI / gpt-6.2-sol
4. OpenGateway / deepseek/deepseek-v4.1-flash-ultrafast
5. OpenGateway / amazon/ergo-1.0-ultrafast

Match the provider name and exact model ID. Skip unavailable, ambiguous or unsupported pairs.
Never substitute Anthropic for Claude Code. Start after the current pair and wrap around.
If the current pair is absent, start at the top. Require high in thinkingLevels.
Call `pi__sessions__session__configure` with model `{provider: row.provider, model: id, thinking: 'high'}`.
Do not change global defaults. Confirm the selected provider and model or report the blocker.
