import { describe, expect, it } from "vitest";
import type { CommandEntry } from "../../lib/chatWs";
import { asSlashCommands, COMPACT_COMMAND, isCuratedCompact, isCuratedReload, mergeCommands, NEW_COMMAND, RELOAD_COMMAND, UPDATE_COMMAND } from "./curatedCommands";

describe("mergeCommands", () => {
  it("appends the curated compact action after the provider-discovered commands", () => {
    const discovered: readonly CommandEntry[] = [
      { name: "hooks", description: "Inspect hooks", source: "extension", syntax: "slash" },
      { name: "todo", description: "Todos", source: "extension", syntax: "slash" },
    ];
    expect(mergeCommands(discovered)).toEqual([...discovered, COMPACT_COMMAND, RELOAD_COMMAND, UPDATE_COMMAND]);
  });

  it("keeps the provider-discovered list untouched and in order when nothing is added", () => {
    const discovered: readonly CommandEntry[] = [
      { name: "compact", description: "Provider compact", source: "extension" },
      { name: "reload", description: "Provider reload", source: "extension" },
      { name: "update", source: "extension" },
    ];
    // A provider-advertised compact suppresses the curated entry: the
    // discovered list is returned by identity, so provider commands stay
    // authoritative and no duplicate /compact row can render.
    expect(mergeCommands(discovered)).toBe(discovered);
  });

  it("offers the curated compact action when nothing was discovered", () => {
    expect(mergeCommands([])).toEqual([COMPACT_COMMAND, RELOAD_COMMAND, UPDATE_COMMAND]);
  });

  it("offers local new-chat navigation only when the composer can create chats", () => {
    expect(mergeCommands([], true)).toEqual([NEW_COMMAND, COMPACT_COMMAND, RELOAD_COMMAND, UPDATE_COMMAND]);
  });

  it("reserves /new without hijacking $new or provider compact", () => {
    const slashNew: CommandEntry = { name: "new", source: "extension" };
    const dollarNew: CommandEntry = { name: "new", source: "skill", syntax: "dollar" };
    const compact: CommandEntry = { name: "compact", source: "extension" };
    const discovered = [slashNew, dollarNew, compact];
    expect(mergeCommands(discovered, true)).toEqual([dollarNew, compact, NEW_COMMAND, RELOAD_COMMAND, UPDATE_COMMAND]);
    expect(discovered).toEqual([slashNew, dollarNew, compact]);
  });
});

describe("asSlashCommands", () => {
  it("normalizes dollar-advertised skills into the slash namespace, leaving slash entries untouched", () => {
    const skill: CommandEntry = { name: "skill:ulw-plan", source: "skill", syntax: "dollar", description: "Planning" };
    const extension: CommandEntry = { name: "hooks", source: "extension", syntax: "slash" };
    const dollarExtension: CommandEntry = { name: "provider-dollar", source: "extension", syntax: "dollar" };
    const legacy: CommandEntry = { name: "prompt-cmd", source: "prompt" };
    const commands = asSlashCommands([skill, extension, dollarExtension, legacy]);
    expect(commands.map((command) => command.syntax)).toEqual(["slash", "slash", "dollar", undefined]);
    expect(commands[0]).toMatchObject({ name: "skill:ulw-plan", source: "skill", description: "Planning" });
    expect(commands[1]).toBe(extension);
    expect(commands[2]).toBe(dollarExtension);
    expect(commands[3]).toBe(legacy);
  });
});

describe("isCuratedCompact", () => {
  it("matches only the curated entry, never a same-named provider command", () => {
    expect(isCuratedCompact(COMPACT_COMMAND)).toBe(true);
    expect(isCuratedCompact({ name: "compact", description: "Provider compact", source: "extension" })).toBe(false);
  });
});

describe("isCuratedReload", () => {
  it("matches only the curated entry, never a same-named provider command", () => {
    expect(isCuratedReload(RELOAD_COMMAND)).toBe(true);
    expect(isCuratedReload({ name: "reload", description: "Provider reload", source: "extension" })).toBe(false);
  });
});
