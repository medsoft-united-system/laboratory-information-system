from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from integration_support import Page, relative_path, public_ca, load_his


class IntegrationBoundaries(unittest.TestCase):
    def test_forms_keep_csrf_separate_and_decode_links(self):
        page = Page('<form action="/connection"><input name="csrf" value="one"><input name="version" value="1"></form>'
                    '<form action="/connection/check"><input name="csrf" value="two"></form>'
                    '<a rel="next" href="/requests?x=1&amp;y=2">Next</a>')
        self.assertEqual(page.form('/connection')['csrf'], 'one')
        self.assertEqual(page.form('/connection/check')['csrf'], 'two')
        self.assertEqual(page.link(rel='next'), '/requests?x=1&y=2')
        with self.assertRaises(ValueError):
            page.form('/requests/missing/perform')

    def test_redirects_and_paths_cannot_leave_lis(self):
        for path in ('https://evil.invalid/', '//evil.invalid/x', 'relative', '/x#fragment'):
            with self.subTest(path=path), self.assertRaises(ValueError):
                relative_path(path)
        self.assertEqual(relative_path('/history?q=hello'), '/history?q=hello')

    def test_private_material_is_rejected_before_mount(self):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / 'ca.pem'
            path.write_text('-----BEGIN PRIVATE KEY-----\nsecret\n-----END PRIVATE KEY-----')
            with self.assertRaises(ValueError):
                public_ca(path)

    def test_incomplete_his_checkout_has_actionable_error(self):
        with tempfile.TemporaryDirectory() as folder:
            with self.assertRaisesRegex(ValueError, 'L10'):
                load_his(Path(folder))


class OperatorPreflight(unittest.TestCase):
    def test_unconfigured_his_is_rejected_before_any_launch(self):
        from run_all import operator_plan
        with tempfile.TemporaryDirectory() as folder:
            his = Path(folder)
            (his / 'scripts').mkdir()
            (his / 'scripts/prepare-lab3-integration.py').touch()
            (his / 'Makefile').touch()
            with self.assertRaisesRegex(ValueError, 'not configured'):
                operator_plan(his, his / 'security', his / 'integration', 'medsoft-lab3')

    def test_missing_security_is_not_generated_silently(self):
        from run_all import operator_plan
        with tempfile.TemporaryDirectory() as folder:
            his = Path(folder)
            (his / 'scripts').mkdir()
            (his / 'scripts/prepare-lab3-integration.py').touch()
            (his / 'Makefile').touch()
            (his / '.env').touch()
            with self.assertRaisesRegex(ValueError, 'HIS_SECURITY_DIR'):
                operator_plan(his, his / 'security', his / 'integration', 'medsoft-lab3')
            self.assertFalse((his / 'security').exists())


if __name__ == '__main__':
    unittest.main()
