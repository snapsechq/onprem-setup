#!/usr/bin/env node
import { execFileSync } from "node:child_process";

const TAG_PREFIX = "snapsec-ctl/";

function git(args) {
  return execFileSync("git", args, { encoding: "utf8" }).trim();
}

function parseSemver(tag) {
  const clean = tag.startsWith(TAG_PREFIX) ? tag.slice(TAG_PREFIX.length) : tag;
  const match = /^v(\d+)\.(\d+)\.(\d+)$/.exec(clean);
  if (!match) return null;
  return {
    major: Number(match[1]),
    minor: Number(match[2]),
    patch: Number(match[3]),
  };
}

function compareSemver(a, b) {
  if (a.major !== b.major) return a.major - b.major;
  if (a.minor !== b.minor) return a.minor - b.minor;
  return a.patch - b.patch;
}

function bumpVersion(latest, bumpType) {
  if (!latest) return "v1.0.0";
  if (bumpType === "major") return `v${latest.major + 1}.0.0`;
  if (bumpType === "minor") return `v${latest.major}.${latest.minor + 1}.0`;
  return `v${latest.major}.${latest.minor}.${latest.patch + 1}`;
}

function main() {
  const args = process.argv.slice(2);
  const dryRun = args.includes("--dry-run");
  const targetArg = args.find((a) => !a.startsWith("--")) || "patch";

  try {
    git(["fetch", "--tags", "--quiet"]);
  } catch (err) {
    console.warn("Warning: git fetch --tags failed, using local tags:", err.message);
  }

  const rawTags = git(["tag", "-l", `${TAG_PREFIX}v*`, "v*"]);
  const parsed = rawTags
    .split("\n")
    .map((t) => t.trim())
    .filter(Boolean)
    .map((tag) => ({ tag, ver: parseSemver(tag) }))
    .filter((item) => item.ver !== null)
    .sort((a, b) => compareSemver(a.ver, b.ver));

  const latest = parsed.length > 0 ? parsed[parsed.length - 1] : null;
  let nextVersion;

  if (/^v?\d+\.\d+\.\d+$/.test(targetArg)) {
    nextVersion = targetArg.startsWith("v") ? targetArg : `v${targetArg}`;
  } else if (["patch", "minor", "major"].includes(targetArg)) {
    nextVersion = bumpVersion(latest?.ver || null, targetArg);
  } else {
    console.error(
      `Invalid argument "${targetArg}". Use patch | minor | major | vX.Y.Z [--dry-run]`
    );
    process.exit(1);
  }

  const nextTag = `${TAG_PREFIX}${nextVersion}`;
  console.log(`Latest tag: ${latest ? latest.tag : "none"}`);
  console.log(`Next tag:   ${nextTag}`);

  if (dryRun) {
    console.log("[dry-run] Skipping git tag and push.");
    return;
  }

  git(["tag", nextTag]);
  git(["push", "origin", nextTag]);
  console.log(`Pushed ${nextTag} to origin — GitHub release workflow triggered.`);
}

main();
