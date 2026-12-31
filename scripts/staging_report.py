"""Optional CI triage. The model may select a fixed hint for a failed check."""
import http.client
import json
import os

HINTS = {
    "staging": "Check the network and storage guards, then repeat the synthetic run.",
    "test": "Review the Go failures, including account isolation and redaction.",
    "smoke": "Compare the local smoke results with the isolated environment.",
    "vulns": "Review dependency findings and the patched versions.",
}
RESULTS = {"success", "failure", "cancelled", "skipped"}


def payload(results):
    if set(results) != set(HINTS) or not all(v in RESULTS for v in results.values()):
        raise ValueError("Invalid check results")
    failed = [k for k, v in results.items() if v == "failure"]
    if not failed:
        raise ValueError("No failures")
    return {
        "model": "gpt-4.1-mini",
        "store": False,
        "max_output_tokens": 64,
        "instructions": ("Pick one failed check to review first. Prioritize security findings "
                         "and isolation failures over ordinary build issues."),
        "input": json.dumps(results, sort_keys=True),
        "text": {"format": {"type": "json_schema", "name": "triage", "strict": True,
                            "schema": {"type": "object", "additionalProperties": False,
                                       "properties": {"focus": {"type": "string", "enum": failed}},
                                       "required": ["focus"]}}},
    }


def choose(results, text):
    choice = json.loads(text)
    for check, hint in HINTS.items():
        if choice == {"focus": check} and results[check] == "failure":
            return hint
    raise ValueError("Invalid choice")


def suggest(results, key):
    body = json.dumps(payload(results)).encode()
    conn = http.client.HTTPSConnection("api.openai.com", timeout=20)
    try:
        conn.request("POST", "/v1/responses", body=body, headers={
            "Content-Type": "application/json", "Authorization": "Bearer " + key})
        response = conn.getresponse()
        if response.status != 200:
            raise ValueError("Request failed")
        result = json.loads(response.read(32768))
        if result["status"] == "completed":
            for message in result["output"]:
                if message["type"] == "message":
                    for item in message["content"]:
                        if item["type"] == "output_text":
                            return choose(results, item["text"])
        raise ValueError("No suggestion")
    finally:
        conn.close()


def self_test():
    """Only fixed states. Fail the manual check if the provider is unavailable."""
    results = dict(staging="failure", test="success", smoke="success", vulns="success")
    key = os.environ.get("OPENAI_API_KEY")
    if not key:
        print("Synthetic triage failed. No key configured.")
        return 1
    try:
        hint = suggest(results, key)
    except (ValueError, KeyError, TypeError, OSError, http.client.HTTPException):
        print("Synthetic triage failed. No valid provider response.")
        return 1
    print("Synthetic staging failure confirmed.", hint)
    return 0


def main():
    results = {name: os.environ["RESULT_" + name.upper()] for name in HINTS}
    key = os.environ.get("OPENAI_API_KEY")
    if not key:
        print("OpenAI triage disabled. No key configured.")
        return
    try:
        print(suggest(results, key))
    except (ValueError, KeyError, TypeError, OSError, http.client.HTTPException):
        print("::warning::Optional triage unavailable. Review the CI checks directly.")


if __name__ == "__main__":
    if os.environ.get("SELF_TEST") == "true":
        raise SystemExit(self_test())
    main()
