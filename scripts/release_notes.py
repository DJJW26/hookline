"""Extract one reviewed release section; fail rather than publish empty notes."""

import argparse
from pathlib import Path
import re
import sys


def release_notes(changelog, tag):
    if not re.fullmatch(r"v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?", tag):
        raise ValueError("expected a version tag such as v0.4.0")
    heading = re.compile(r"^## \[([^\]]+)\](?:[^\n]*)$", re.MULTILINE)
    sections = list(heading.finditer(changelog))
    matches = [i for i, section in enumerate(sections) if section[1] == tag]
    if len(matches) != 1:
        raise ValueError(f"expected exactly one changelog section for {tag}")
    index = matches[0]
    start = sections[index].end()
    end = sections[index + 1].start() if index + 1 < len(sections) else len(changelog)
    notes = changelog[start:end].strip()
    if not notes or not re.search(r"^[-*] \S", notes, re.MULTILINE):
        raise ValueError(f"changelog section for {tag} has no release entries")
    # Published notes are rendered on GitHub, so resolve repository-relative links.
    base = f"https://github.com/DJJW26/hookline/blob/{tag}/"
    notes = re.sub(r"(?<=\]\()(?!(?:[A-Za-z][A-Za-z0-9+.-]*:|#|/))([^\s)]+)",
                   lambda match: base + match[1], notes)
    return notes + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag")
    parser.add_argument("--changelog", type=Path, default=Path("CHANGELOG.md"))
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    try:
        notes = release_notes(args.changelog.read_text(encoding="utf-8"), args.tag)
    except (OSError, ValueError) as error:
        parser.exit(1, f"release notes: {error}\n")
    if args.output:
        args.output.write_text(notes, encoding="utf-8")
    else:
        sys.stdout.write(notes)


if __name__ == "__main__":
    main()
