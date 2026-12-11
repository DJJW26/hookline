"""Checks for the release publication boundary, without network access."""

import unittest

from release_notes import release_notes


class ReleaseNotesTests(unittest.TestCase):
    def test_extracts_only_requested_section_and_resolves_local_links(self):
        source = """# Changelog
## [Unreleased]
- Not released yet.
## [v1.2.3] - 2026-12-08
### Fixed
- See [guide](docs/SOURCE.md#limits) and [web](https://example.com).
## [v1.2.2] - 2026-12-01
- Older change.
"""
        notes = release_notes(source, "v1.2.3")
        self.assertIn("blob/v1.2.3/docs/SOURCE.md#limits", notes)
        self.assertIn("[web](https://example.com)", notes)
        self.assertNotIn("Not released", notes)
        self.assertNotIn("Older change", notes)

    def test_rejects_missing_empty_duplicate_and_invalid_sections(self):
        for source, tag in [
            ("## [Unreleased]\n- Pending\n", "v1.2.3"),
            ("## [v1.2.3]\n### Added\n", "v1.2.3"),
            ("## [v1.2.3]\n- A\n## [v1.2.3]\n- B\n", "v1.2.3"),
            ("## [Unreleased]\n- Pending\n", "Unreleased"),
            ("", "../../other"),
        ]:
            with self.subTest(source=source, tag=tag):
                with self.assertRaises(ValueError):
                    release_notes(source, tag)


if __name__ == "__main__":
    unittest.main()
