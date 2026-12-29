import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { withPictureAddresses } from "./client-transport";

const PATH = `/api/pictures/${"a1".repeat(16)}.png`;

describe("addresses of pictures (TON-622)", () => {
  it("get the server in front, wherever they stand in an answer", () => {
    const answer = JSON.stringify({ avatarUrl: PATH, workspaces: [{ logoUrl: PATH, name: "x" }] });
    assert.deepEqual(JSON.parse(withPictureAddresses(answer, "https://example.com")), {
      avatarUrl: `https://example.com${PATH}`, workspaces: [{ logoUrl: `https://example.com${PATH}`, name: "x" }],
    });
  });

  it("leave text, other addresses and a server without an address of its own alone", () => {
    for (const value of [{ text: `see "${PATH}"` }, { avatarUrl: "https://example.com/a.png" }, { url: "/api/pictures/other.png" }]) {
      assert.deepEqual(JSON.parse(withPictureAddresses(JSON.stringify(value), "https://example.com")), value);
    }
    assert.equal(withPictureAddresses(JSON.stringify({ avatarUrl: PATH }), ""), JSON.stringify({ avatarUrl: PATH }));
  });
});
