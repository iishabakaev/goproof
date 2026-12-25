"""Check the Pages workflow locally without running any GitHub actions."""

import subprocess
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

import yaml


workflow = yaml.load(Path(".github/workflows/site.yml").read_text(), Loader=yaml.BaseLoader)
build = workflow["jobs"]["build"]
deploy = workflow["jobs"]["deploy"]


class WorkflowTest(unittest.TestCase):
    def test_permissions_and_artifact(self):
        self.assertEqual(set(workflow["jobs"]), {"build", "deploy"})
        self.assertEqual(workflow["permissions"], {"contents": "read"})
        self.assertNotIn("permissions", build)
        self.assertEqual(deploy["permissions"], {"pages": "write", "id-token": "write"})
        self.assertEqual(deploy["environment"], {
            "name": "github-pages", "url": "${{ steps.deployment.outputs.page_url }}",
        })
        self.assertEqual(deploy["steps"], [{"id": "deployment", "uses": "actions/deploy-pages@v4"}])
        check, upload = build["steps"][-2:]
        self.assertNotIn("if", check)
        self.assertNotIn("continue-on-error", check)
        self.assertEqual(check["run"].splitlines()[-3:], [
            "site/.venv/bin/mkdocs build -f site/mkdocs.yml",
            "site/.venv/bin/python site/check.py",
            "site/.venv/bin/python site/test_check.py -v",
        ])
        self.assertEqual(upload["uses"], "actions/upload-pages-artifact@v4")
        self.assertEqual(upload["with"], {"path": "public/goproof"})

    def test_dispatch(self):
        self.assertEqual(workflow["on"], {
            "pull_request": "", "push": {"branches": ["main"]}, "workflow_dispatch": "",
        })
        source = build["steps"][0]
        self.assertEqual(source["id"], "source")
        self.assertEqual(build["outputs"]["publish"], "${{ steps.source.outputs.publish }}")
        self.assertEqual(build["steps"][-1]["if"], "steps.source.outputs.publish == 'true'")
        self.assertEqual(deploy["needs"], "build")
        self.assertEqual(deploy["if"], "needs.build.result == 'success' && needs.build.outputs.publish == 'true'")

        main = "refs/heads/main"
        manual = "workflow_dispatch"
        cases = [
            ("pull_request", "refs/pull/1/merge", False),
            ("push", main, False),
            (manual, "refs/heads/topic", False),
            (manual, "refs/heads/Main", False),
            (manual, "refs/tags/main", False),
            (manual, main, True),
        ]
        for event, ref, expected in cases:
            with self.subTest(event=event, ref=ref), TemporaryDirectory() as tmp:
                output = Path(tmp, "output")
                output.touch()
                subprocess.run(["bash", "-ec", source["run"]], check=True, cwd=tmp, env={
                    "GITHUB_EVENT_NAME": event, "GITHUB_REF": ref, "GITHUB_OUTPUT": str(output),
                })
                self.assertEqual(output.read_text(), "publish=true\n" if expected else "")


if __name__ == "__main__":
    unittest.main()
