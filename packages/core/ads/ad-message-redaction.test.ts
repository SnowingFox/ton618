import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import { AD_MESSAGE_MAX_CHARS, adTopicFromMessage } from "./ad-message-redaction";

describe("adTopicFromMessage", () => {
  test("keeps an ordinary question as written", () => {
    const q = "How do I set up a PostgreSQL database for my Next.js app?";
    assert.equal(adTopicFromMessage(q), q);
  });

  const cuts: Array<[string, string, string]> = [
    ["a code block", "Why does this query fail?\n```sql\nselect * from payroll\n```", "payroll"],
    ["an unclosed code block", "Why does this query fail?\n```\nselect * from payroll", "payroll"],
    ["a connection string", "Connect my app to postgres://admin:hunter2@10.0.0.4/app please", "hunter2"],
    ["an API key", `Call the API with ${"sk-test-" + "a1b2c3d4".repeat(4)} for me`, "a1b2c3"],
    ["a named secret", "Set DB_PASSWORD=hunter2 in the environment file", "hunter2"],
    ["a bearer header", "Send Authorization Bearer abc.def with the request", "abc.def"],
    ["an email address", "Send the weekly report to jane@example.com every Monday", "jane"],
    ["an internal host", "Deploy the service to build.corp.example.net tonight", "corp"],
    ["an IP address", "Check why 192.168.1.20 refuses my connection", "192.168"],
    ["a file path", "Explain the config in /Users/jane/acme/config.yml to me", "acme"],
  ];
  for (const [name, message, secret] of cuts) {
    test(`cuts ${name}`, () => {
      const topic = adTopicFromMessage(message);
      assert.ok(topic, "the topic itself is kept");
      assert.ok(!topic.includes(secret), topic);
    });
  }

  test("a message with nothing left makes no request", () => {
    assert.equal(adTopicFromMessage("```\nconst a = 1\n```"), null);
    assert.equal(adTopicFromMessage("ok"), null);
  });

  test("is capped", () => {
    assert.ok(adTopicFromMessage("word ".repeat(500))!.length <= AD_MESSAGE_MAX_CHARS);
  });
});
