#!/usr/bin/env node
// Checks the signatures of in-app update files and writes the update manifest
// (latest.json) that the app's updater reads from the latest release.
//
//   node update-manifest.mjs verify <file> <file.sig>
//       Fails unless <file.sig> is a valid signature of <file> by the update key.
//   node update-manifest.mjs files <version>
//       Prints the names of the update files and their signatures, one a line.
//   node update-manifest.mjs notes <version> en|zh
//       Prints the bullets for one language of a new release draft.
//   node update-manifest.mjs manifest <version> <tag> <owner/repo> <dir>
//       Prints latest.json, from the signatures in <dir>.
//
// The update key is the public key in src-tauri/tauri.conf.json, the one the
// app checks updates against. Signatures are minisign signatures, as
// `tauri signer sign` writes them, base64-encoded.
import { draftBullets, readHighlights } from './release-notes.mjs';
import { createHash, createPublicKey, verify } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { basename, dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));

function fail(message) {
  console.error(message);
  process.exit(1);
}

// The update file of each platform the updater looks up, by the key it looks
// up: {os}-{arch}-{installer}. The macOS app is universal, so both Apple
// architectures get the same file. There is no entry for .deb or .rpm
// installs, which do not update themselves.
function platforms(version) {
  const app = `TokenDot-${version}-universal.app.tar.gz`;
  return {
    'darwin-aarch64-app': app,
    'darwin-x86_64-app': app,
    'windows-x86_64-nsis': `TokenDot-${version}-windows-x64-setup.exe`,
    'windows-aarch64-nsis': `TokenDot-${version}-windows-arm64-setup.exe`,
    'linux-x86_64-appimage': `TokenDot-${version}-linux-x86_64.AppImage`,
    'linux-aarch64-appimage': `TokenDot-${version}-linux-aarch64.AppImage`,
  };
}

// A minisign public key: "Ed", an 8-byte key ID and the 32-byte Ed25519 key.
function publicKey() {
  const conf = JSON.parse(readFileSync(join(here, '../src-tauri/tauri.conf.json'), 'utf8'));
  const text = Buffer.from(conf.plugins.updater.pubkey, 'base64').toString('utf8');
  const raw = Buffer.from(text.trim().split('\n').at(-1), 'base64');
  if (raw.length !== 42 || raw.subarray(0, 2).toString() !== 'Ed') fail('tauri.conf.json has no minisign public key in plugins.updater.pubkey.');
  const spki = Buffer.concat([Buffer.from('302a300506032b6570032100', 'hex'), raw.subarray(10)]);
  return { id: raw.subarray(2, 10), key: createPublicKey({ key: spki, format: 'der', type: 'spki' }) };
}

// Reads a signature file and checks everything but the signed bytes: the key
// that made it, the signature over its trusted comment, and the file name the
// comment gives (tauri signer writes the name of the file it signed there).
function signature(path, pub, name) {
  const lines = Buffer.from(readFileSync(path, 'utf8').trim(), 'base64').toString('utf8').split('\n');
  const sig = Buffer.from(lines[1] ?? '', 'base64');
  const comment = (lines[2] ?? '').replace(/^trusted comment: /, '');
  const global = Buffer.from(lines[3] ?? '', 'base64');
  if (sig.length !== 74 || global.length !== 64 || !lines[2]?.startsWith('trusted comment: ')) fail(`${path} is not a minisign signature.`);
  const algorithm = sig.subarray(0, 2).toString();
  if (algorithm !== 'ED' && algorithm !== 'Ed') fail(`${path} uses an unknown signature algorithm.`);
  if (!sig.subarray(2, 10).equals(pub.id)) fail(`${path} was made with another key than the one in tauri.conf.json.`);
  const bytes = sig.subarray(10);
  if (!verify(null, Buffer.concat([bytes, Buffer.from(comment, 'utf8')]), pub.key, global)) fail(`${path}: the trusted comment's signature is invalid.`);
  const signed = /(?:^|\t)file:([^\t]*)/.exec(comment)?.[1];
  if (signed !== name) fail(`${path} signs ${signed ?? 'an unnamed file'}, not ${name}.`);
  return { encoded: readFileSync(path, 'utf8').trim(), algorithm, bytes, comment };
}

const [command, ...args] = process.argv.slice(2);
switch (command) {
  case 'notes': {
    const [version, lang] = args;
    if (!version || !['en', 'zh'].includes(lang)) fail('Usage: update-manifest.mjs notes <version> en|zh');
    console.log(draftBullets(readHighlights(version), lang));
    break;
  }
  case 'verify': {
    const [file, sigPath] = args;
    if (!file || !sigPath) fail('Usage: update-manifest.mjs verify <file> <file.sig>');
    const pub = publicKey();
    const s = signature(sigPath, pub, basename(file));
    const data = readFileSync(file);
    // "ED" signs the BLAKE2b-512 hash of the file, the legacy "Ed" the file itself.
    const message = s.algorithm === 'ED' ? createHash('blake2b512').update(data).digest() : data;
    if (!verify(null, message, pub.key, s.bytes)) fail(`${sigPath} is not a valid signature of ${file}.`);
    console.log(`${file}: signature OK`);
    break;
  }
  case 'files': {
    const [version] = args;
    if (!version) fail('Usage: update-manifest.mjs files <version>');
    for (const name of new Set(Object.values(platforms(version)))) console.log(`${name}\n${name}.sig`);
    break;
  }
  case 'manifest': {
    const [version, tag, repo, dir] = args;
    if (!version || !tag || !repo || !dir) fail('Usage: update-manifest.mjs manifest <version> <tag> <owner/repo> <dir>');
    const pub = publicKey();
    const entries = {};
    for (const [key, name] of Object.entries(platforms(version))) {
      const s = signature(join(dir, `${name}.sig`), pub, name);
      entries[key] = {
        signature: s.encoded,
        url: `https://github.com/${repo}/releases/download/${encodeURIComponent(tag)}/${encodeURIComponent(name)}`,
      };
    }
    const manifest = {
      version,
      highlights: readHighlights(version),
      notes: `https://github.com/${repo}/releases/tag/${encodeURIComponent(tag)}`,
      pub_date: new Date().toISOString().replace(/\.\d+Z$/, 'Z'),
      platforms: entries,
    };
    console.log(JSON.stringify(manifest, null, 2));
    break;
  }
  default:
    fail('Usage: update-manifest.mjs verify|files|notes|manifest ...');
}
