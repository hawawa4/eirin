import json
import os
import tempfile
import unittest
from pathlib import Path

from eirinstack import spcc
from eirinstack.fitshead import read_header
from fitsutil import write_fits


class SpccTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())

    def header(self, **cards):
        return read_header(write_fits(self.tmp / "h.fit", 2, 2, cards))

    def test_seestar_models(self):
        cases = [
            ({"TELESCOP": "S50 Pro_8dc7900b"}, "S50 Pro"),
            ({"CREATOR": "ZWO Seestar S30 Pro"}, "S30 Pro"),
            ({"INSTRUME": "Seestar S50"}, "S50"),
            ({"INSTRUME": "imx585"}, "S30 Pro"),
            ({"INSTRUME": "ZWO ASI2600MC Pro"}, ""),
            ({"TELESCOP": "RS50X"}, ""),
        ]
        for cards, want in cases:
            self.assertEqual(spcc.seestar_model(self.header(**cards)), want, cards)

    def test_guess(self):
        self.assertEqual(spcc.guess(self.header(CREATOR="ZWO Seestar S50 Pro", FILTER="LP")),
                         ("ZWO Seestar S50 Pro", "ZWO Seestar LP"))
        self.assertEqual(spcc.guess(self.header(TELESCOP="S30_abc", FILTER="IRCUT")), ("ZWO Seestar S30", "UV/IR Block"))
        self.assertEqual(spcc.guess(self.header(INSTRUME="ZWO ASI533MC Pro")), ("", ""))

    def test_names_from_database(self):
        db = self.tmp / "siril-spcc-database"
        for sub in ("osc_sensors", "osc_filters", "wb_refs"):
            (db / sub).mkdir(parents=True)
        (db / "osc_sensors" / "cam.json").write_text(json.dumps(
            [{"model": "ZWO ASI533MC", "name": "ZWO ASI533MC R", "channel": "RED"},
             {"model": "ZWO ASI533MC", "name": "ZWO ASI533MC G", "channel": "GREEN"}]))
        (db / "osc_filters" / "f.json").write_text(json.dumps({"name": "Optolong L-Pro", "model": "x"}))
        (db / "osc_filters" / "spcc-database-schema.json").write_text(json.dumps({"name": "schema!"}))
        (db / "osc_filters" / "broken.json").write_text("{")
        (db / "wb_refs" / "w.json").write_text(json.dumps({"name": "G2V"}))
        self.assertIn("ZWO ASI533MC", spcc.sensors(db))
        self.assertNotIn("ZWO ASI533MC R", spcc.sensors(db))
        self.assertIn("ZWO Seestar S50", spcc.sensors(db))  # always offered
        filters = spcc.filters(db)
        self.assertEqual(filters[0], "No filter")
        self.assertIn("Optolong L-Pro", filters)
        self.assertNotIn("schema!", filters)
        self.assertIn("G2V", spcc.white_refs(db))
        self.assertIn("Average Spiral Galaxy", spcc.white_refs(None))

    def test_find_database_next_to_siril_data(self):
        db = self.tmp / "share" / "siril-spcc-database"
        (db / "osc_sensors").mkdir(parents=True)
        (db / "wb_refs").mkdir()
        old = os.environ.pop("EIRIN_STACK_SPCC_DB", None)
        try:
            self.assertEqual(spcc.find_database(str(self.tmp / "share" / "siril")), db)
        finally:
            if old is not None:
                os.environ["EIRIN_STACK_SPCC_DB"] = old


if __name__ == "__main__":
    unittest.main()
