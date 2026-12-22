#!/usr/bin/env python3
"""Validate and optionally upload a tested release directory. Never create a release."""
import argparse
import hashlib
import json
from pathlib import Path
import plistlib
import re
import shutil
import subprocess
import tempfile
import xml.etree.ElementTree as ET

REPO = "croutoncreations/redline"
ROOT = f"https://github.com/{REPO}/releases"
SPARKLE = "{http://www.andymatuschak.org/xml-namespaces/sparkle}"
PUBLIC_KEY = "i4t0Xawz/eYSWAyl+Bp2EEP+oN3EhEtrYeyB7wAD0fU="


def require(ok, message):
    if not ok:
        raise ValueError(message)


def run(*args):
    return subprocess.check_output(args, text=True).strip()


def gh(*args):
    return json.loads(run("gh", *args, "--repo", REPO))


def digest(path):
    return "sha256:" + hashlib.sha256(path.read_bytes()).hexdigest()


def verify_bundle(dmg, version, build):
    run("codesign", "--verify", "--strict", "-R", "=anchor apple generic and certificate leaf[subject.OU] = VALSDN267N", dmg)
    run("xcrun", "stapler", "validate", dmg)
    with tempfile.TemporaryDirectory() as mount:
        run("hdiutil", "attach", "-readonly", "-nobrowse", "-mountpoint", mount, dmg)
        try:
            app = Path(mount) / "Redline.app"
            run("codesign", "--verify", "--deep", "--strict", "-R",
                "=anchor apple generic and certificate leaf[subject.OU] = VALSDN267N", app)
            run("xcrun", "stapler", "validate", app)
            info = plistlib.loads((app / "Contents/Info.plist").read_bytes())
            for field, expected in {
                "CFBundleIdentifier": "ai.redline.mac",
                "CFBundleVersion": build, "CFBundleShortVersionString": version,
                "SUFeedURL": ROOT + "/latest/download/appcast.xml", "SUPublicEDKey": PUBLIC_KEY,
            }.items():
                require(info[field] == expected, f"Unexpected {field}")
            return run(app / "Contents/Resources/bin/redline", "version")
        finally:
            run("hdiutil", "detach", mount)


def assets(source_dir, directory, tag):
    # Snapshot the selected files before verification. A rebuild during the
    # workflow wait must never substitute different bytes for the tested ones.
    def stage(name):
        return shutil.copyfile(source_dir / name, directory / name)

    stage("appcast.xml")
    feed = directory / "appcast.xml"
    items = ET.parse(feed).findall("channel/item")
    require(items, "Empty appcast")
    current = items[0]
    version = tag[1:]
    build = current.findtext(SPARKLE + "version", "")
    require(re.fullmatch(r"[1-9][0-9]*", build), "Invalid build")
    require(current.findtext(SPARKLE + "shortVersionString") == version, "Wrong feed version")
    require(all(int(i.findtext(SPARKLE + "version")) < int(build) for i in items[1:]),
            "Feed contains duplicate or newer builds")
    dmg = stage(f"Redline-{version}-universal.dmg")
    checksum = stage(dmg.name + ".sha256")
    require(checksum.read_text().split() == [digest(dmg)[7:], dmg.name], "DMG checksum mismatch")
    files = [dmg, checksum]
    require(len(current.findall("enclosure")) == 1, "Expected one full update")
    for enc in current.iter("enclosure"):
        name = dmg.name
        if enc is not current.find("enclosure"):
            source = enc.get(SPARKLE + "deltaFrom", "")
            require(re.fullmatch(r"[1-9][0-9]*", source) and int(source) < int(build), "Bad delta")
            name = f"Redline{build}-{source}.delta"
            require(directory / name not in files, "Duplicate delta")
            files.append(stage(name))
        require(enc.get("url") == f"{ROOT}/download/{tag}/{name}", f"Unexpected URL for {name}")
        path = directory / name
        require(str(path.stat().st_size) == enc.get("length"), f"Size mismatch for {name}")
        run("swift", Path(__file__).with_name("verify-sparkle.swift"), PUBLIC_KEY,
            path, enc.get(SPARKLE + "edSignature", ""))
    stamp = verify_bundle(dmg, version, build)
    match = re.fullmatch(r"redline " + re.escape(version) + r" \(([0-9a-f]{7,40}), .+\)", stamp)
    require(match, "Missing release commit in bundled CLI")
    return files + [feed], match[1]


def release_ready(tag, commit, publish):
    sha = run("gh", "api", f"repos/{REPO}/commits/{tag}", "--jq", ".sha")
    require(sha.startswith(commit), "Tag does not match the built CLI")
    runs = gh("run", "list", "--workflow", "release.yml", "--branch", tag, "--event", "push",
              "--commit", sha, "--limit", "1", "--json", "databaseId,status,conclusion")
    require(runs, "No Release run for this tag and commit")
    latest = runs[0]
    if publish and latest["status"] != "completed":
        subprocess.run(["gh", "run", "watch", str(latest["databaseId"]), "--repo", REPO,
                        "--exit-status", "--interval", "30"], check=True)
    else:
        require(latest["conclusion"] == "success", "Release run has not succeeded")
    release = gh("release", "view", "--json", "tagName,isDraft,isPrerelease,assets")
    require(release["tagName"] == tag and not release["isDraft"] and not release["isPrerelease"],
            "Expected the latest published stable release")
    return {asset["name"]: asset.get("digest") for asset in release["assets"]}


def upload(files, tag, commit, publish):
    remote = release_ready(tag, commit, publish)
    expected = {path.name: digest(path) for path in files}
    for name, value in expected.items():
        require(name not in remote or remote[name] == value, f"Conflicting remote asset: {name}")
    for index, path in enumerate(files):
        if path.name in remote:
            require(remote[path.name] == expected[path.name], f"Conflicting remote asset: {path.name}")
            print("Already verified", path.name)
            continue
        if not publish:
            print("Would upload", path.name)
            continue
        require(digest(path) == expected[path.name], f"File changed: {path.name}")
        run("gh", "release", "upload", tag, path, "--repo", REPO)
        remote = release_ready(tag, commit, False)
        for uploaded in files[:index + 1]:
            require(remote.get(uploaded.name) == expected[uploaded.name],
                    f"Upload verification failed: {uploaded.name}")
        print("Uploaded and verified", path.name)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag", help="Stable release tag, e.g. v0.1.15")
    parser.add_argument("directory", type=Path, help="Directory containing the signed release files")
    parser.add_argument("--publish", action="store_true", help="Wait for Release and upload missing files")
    args = parser.parse_args()
    try:
        require(re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", args.tag), "Expected vX.Y.Z")
        with tempfile.TemporaryDirectory() as staged:
            paths, revision = assets(args.directory.resolve(), Path(staged), args.tag)
            print("Validated local release", args.tag, revision)
            upload(paths, args.tag, revision, args.publish)
    except (ValueError, OSError, KeyError, ET.ParseError, subprocess.CalledProcessError) as error:
        raise SystemExit(str(error))
