"""No connection or credential needed for the CI reporting tests."""
import io
import json
import sys
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import staging_report as report


class ReportTest(unittest.TestCase):
    def setUp(self):
        self.results = dict(staging="failure", test="success", vulns="success", smoke="success")

    def test_closed_input(self):
        for invalid in [dict(self.results, staging="sensitive"), dict(self.results, logs="sensitive"),
                        {}, dict(self.results, staging=None)]:
            with self.assertRaises(ValueError):
                report.payload(invalid)
        with patch.dict("os.environ", {"API_KEY": "sentinel", "GITHUB_EVENT_PATH": "sentinel"}):
            body = report.payload(self.results)
        self.assertNotIn("sentinel", json.dumps(body))
        self.assertEqual(json.loads(body["input"]), self.results)
        self.assertFalse(body["store"])

    def test_model_cannot_supply_summary_text(self):
        for output in ["sensitive", '{"focus":"other"}', '{"focus":"staging","logs":"sensitive"}',
                       '{"focus":"test"}']:
            with self.assertRaises(ValueError):
                report.choose(self.results, output)
        self.assertEqual(report.choose(self.results, '{"focus":"staging"}'), report.HINTS["staging"])

    def test_synthetic_dispatch(self):
        with patch.dict("os.environ", {"OPENAI_API_KEY": "sentinel", "RESULT_TEST": "failure"}, clear=True), \
                patch.object(report, "suggest", return_value=report.HINTS["staging"]) as suggest, \
                patch("sys.stdout", new_callable=io.StringIO) as out:
            self.assertEqual(report.self_test(), 0)
            suggest.assert_called_once_with(self.results, "sentinel")
            suggest.side_effect = ValueError("private response")
            self.assertEqual(report.self_test(), 1)
            self.assertNotIn("private response", out.getvalue())
            self.assertNotIn("sentinel", out.getvalue())
        with patch.dict("os.environ", {}, clear=True), patch.object(report, "suggest") as suggest, patch("sys.stdout"):
            self.assertEqual(report.self_test(), 1)
            suggest.assert_not_called()

    def test_transport(self):
        with patch.object(report.http.client, "HTTPSConnection") as constructor:
            conn = constructor.return_value
            response = conn.getresponse.return_value
            response.status = 200
            response.read.return_value = json.dumps({"status": "completed", "output": [
                {"type": "message", "content": [{"type": "output_text", "text": '{"focus":"staging"}'}]}
            ]}).encode()
            self.assertEqual(report.suggest(self.results, "sentinel"), report.HINTS["staging"])
            constructor.assert_called_once_with("api.openai.com", timeout=20)
            self.assertEqual(conn.request.call_args.args[:2], ("POST", "/v1/responses"))
            response.status = 302
            with self.assertRaises(ValueError):
                report.suggest(self.results, "sentinel")


if __name__ == "__main__":
    unittest.main()
