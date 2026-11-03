import sys
from openai import OpenAI
from anthropic import Anthropic

BASE = "http://127.0.0.1:18443"
KEY = "axg_k1_s3cr3t"
PHONE = "13800138000"
PLACEHOLDER = "[[PII_PHONE_CN]]"
failures = []

# --- OpenAI Python SDK ---
try:
    client = OpenAI(base_url=BASE + "/v1", api_key=KEY, timeout=30)
    text, finish = "", None
    with client.chat.completions.create(
        model="gpt",
        messages=[{"role": "user", "content": f"call {PHONE}"}],
        stream=True,
    ) as stream:
        for chunk in stream:
            if chunk.choices:
                delta = chunk.choices[0].delta.content
                if delta:
                    text += delta
                if chunk.choices[0].finish_reason:
                    finish = chunk.choices[0].finish_reason
    print(f"openai text={text!r} finish={finish}")
    if PHONE in text:
        failures.append("openai: raw phone leaked")
    if PLACEHOLDER not in text:
        failures.append("openai: placeholder missing")
    if finish != "stop":
        failures.append(f"openai: finish_reason={finish}")
except Exception as exc:  # noqa: BLE001
    failures.append(f"openai sdk error: {exc}")

# --- Anthropic Python SDK ---
try:
    client = Anthropic(base_url=BASE, api_key=KEY, timeout=30)
    text = ""
    stops = 0
    with client.messages.create(
        model="claude",
        max_tokens=64,
        messages=[{"role": "user", "content": "hi"}],
        stream=True,
    ) as stream:
        for event in stream:
            if event.type == "content_block_delta" and getattr(event.delta, "text", None):
                text += event.delta.text
            if event.type == "message_stop":
                stops += 1
    print(f"anthropic text={text!r} message_stop={stops}")
    if PHONE in text:
        failures.append("anthropic: raw phone leaked")
    if PLACEHOLDER not in text:
        failures.append("anthropic: placeholder missing")
    if stops != 1:
        failures.append(f"anthropic: message_stop count={stops}")
except Exception as exc:  # noqa: BLE001
    failures.append(f"anthropic sdk error: {exc}")

if failures:
    print("FAIL:", "; ".join(failures))
    sys.exit(1)
print("SDK REPLAY OK")
