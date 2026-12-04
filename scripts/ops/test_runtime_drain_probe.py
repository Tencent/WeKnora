"""Local stdlib network regression; the independent CI still requires nginx."""
import json
from pathlib import Path
import tempfile
import unittest

from runtime_drain_probe import Backend, Timeline, read_stream


class RuntimeDrainCallbackTests(unittest.TestCase):
    def test_real_client_callback_records_completion_and_missing_terminal(self):
        with tempfile.TemporaryDirectory(prefix='knowhub-drain-callback-') as directory:
            root = Path(directory).resolve()
            self.assertEqual(root.parent, Path(tempfile.gettempdir()).resolve())
            timeline = Timeline(root/'timeline.jsonl')
            backend = Backend('synthetic-local', timeline)
            try:
                complete = read_stream(backend.port, '/stream?count=3&interval=.01', timeline)
                incomplete = read_stream(backend.port, '/no-tail?count=4&interval=.01', timeline)
                self.assertEqual(complete['classification'], 'complete')
                self.assertTrue(complete['terminal'])
                self.assertEqual(len(complete['chunks']), 3)
                self.assertEqual(incomplete['classification'], 'eof_without_terminal')
                self.assertFalse(incomplete['terminal'])
                self.assertEqual(len(incomplete['chunks']), 4)
                rows = [json.loads(x) for x in timeline.path.read_text().splitlines()]
                observed = [x for x in rows if x['event'] == 'client_observation']
                self.assertEqual(len(observed), 2)
                for row in observed:
                    self.assertGreaterEqual(row['elapsed_seconds'], 0)
                    self.assertGreater(row['request_elapsed_seconds'], 0)
            finally:
                backend.close()


if __name__ == '__main__':
    unittest.main()
