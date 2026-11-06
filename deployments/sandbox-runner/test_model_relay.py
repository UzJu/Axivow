import importlib.util
import io
import unittest
from pathlib import Path

spec = importlib.util.spec_from_file_location('relay', Path(__file__).with_name('model-relay.py'))
relay = importlib.util.module_from_spec(spec)
spec.loader.exec_module(relay)

class RelayTests(unittest.TestCase):
    def test_route_path_strips_query_string(self):
        self.assertEqual(relay.route_path('/v1/messages?beta=true'), '/v1/messages')
        self.assertEqual(relay.route_path('/v1/messages'), '/v1/messages')

    def test_stream_event_encoding(self):
        handler = relay.Relay.__new__(relay.Relay)
        handler.wfile = io.BytesIO()
        handler.event('content_block_delta', {'index': 0, 'delta': {'type': 'text_delta', 'text': 'hello'}})
        result = handler.wfile.getvalue().decode()
        self.assertIn('event: content_block_delta\n', result)
        self.assertIn('"text": "hello"', result)
        self.assertTrue(result.endswith('\n\n'))

if __name__ == '__main__':
    unittest.main()
