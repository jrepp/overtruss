"""Hold the legibility arithmetic in scripts/design.py to known values."""
import copy
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent / "scripts"))
import design  # noqa: E402


class Legibility(unittest.TestCase):
    def test_contrast_matches_wcag_reference_values(self):
        self.assertAlmostEqual(design.contrast("#000000", "#ffffff"), 21.0, places=2)
        self.assertAlmostEqual(design.contrast("#777777", "#ffffff"), 4.48, places=2)
        self.assertAlmostEqual(design.contrast("#fff", "#ffffff"), 1.0, places=2)

    def test_red_and_green_collapse_under_red_green_deficiency(self):
        full = design.distance("#d7191c", "#1a9641")
        for kind in ("protanopia", "deuteranopia"):
            self.assertLess(design.distance("#d7191c", "#1a9641", kind), full * 0.7)

    def test_blue_and_yellow_stay_apart_under_red_green_deficiency(self):
        for kind in ("protanopia", "deuteranopia"):
            self.assertGreater(design.distance("#2c5fd4", "#e8c21a", kind), 40)

    def test_the_committed_palette_is_legible(self):
        self.assertEqual(design.legibility(), [])

    def test_a_weak_link_colour_and_a_confusable_pair_are_reported(self):
        saved = copy.deepcopy(design.TOKENS)
        try:
            design.HUES["violet"]["dark"] = "#6e34b3"
            design.HUES["teal"]["light"] = "#c8284a"
            problems = "\n".join(design.legibility())
        finally:
            design.TOKENS.clear()
            design.TOKENS.update(saved)
            design.HUES = design.TOKENS["hues"]
        self.assertIn("pages dark accent on bg", problems)
        self.assertIn("teal and crimson (light step)", problems)


if __name__ == "__main__":
    unittest.main()
