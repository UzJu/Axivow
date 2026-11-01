"""Networkless container model channel. Parent process holds real credentials."""
import base64
import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

class Relay(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        size = int(self.headers.get('Content-Length', '0'))
        if size < 1 or size > 262144:
            self.send_error(413)
            return
        body = self.rfile.read(size)
        if self.path == '/v1/messages/count_tokens':
            self.send_json({'input_tokens': max(1, len(body) // 3)})
            return
        if self.path != '/v1/messages':
            self.send_error(404)
            return
        try:
            request = json.loads(body)
            print(json.dumps({'body': base64.b64encode(body).decode()}), flush=True)
            response = json.loads(sys.stdin.readline())
            raw = base64.b64decode(response['body'])
            if response['status'] != 200:
                self.send_response(502)
                self.send_header('Content-Type', 'application/json')
                self.end_headers()
                self.wfile.write(raw)
                return
            result = json.loads(raw)
            if not request.get('stream'):
                self.send_json(result)
                return
            self.send_response(200)
            self.send_header('Content-Type', 'text/event-stream')
            self.end_headers()
            self.event('message_start', {'message': {**result, 'content': [], 'stop_reason': None, 'stop_sequence': None}})
            for index, block in enumerate(result.get('content', [])):
                kind = block.get('type')
                if kind == 'text':
                    self.event('content_block_start', {'index': index, 'content_block': {'type': 'text', 'text': ''}})
                    self.event('content_block_delta', {'index': index, 'delta': {'type': 'text_delta', 'text': block.get('text', '')}})
                elif kind == 'tool_use':
                    self.event('content_block_start', {'index': index, 'content_block': {**block, 'input': {}}})
                    self.event('content_block_delta', {'index': index, 'delta': {'type': 'input_json_delta', 'partial_json': json.dumps(block.get('input', {}))}})
                else:
                    self.event('content_block_start', {'index': index, 'content_block': block})
                self.event('content_block_stop', {'index': index})
            self.event('message_delta', {'delta': {'stop_reason': result.get('stop_reason'), 'stop_sequence': result.get('stop_sequence')}, 'usage': result.get('usage', {})})
            self.event('message_stop', {})
        except (ValueError, KeyError, BrokenPipeError):
            self.close_connection = True

    def send_json(self, value):
        raw = json.dumps(value).encode()
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def event(self, kind, value):
        self.wfile.write(('event: ' + kind + '\ndata: ' + json.dumps({'type': kind, **value}) + '\n\n').encode())
        self.wfile.flush()

if __name__ == '__main__':
    server = HTTPServer(('127.0.0.1', 8099), Relay)
    print('READY', flush=True)
    server.serve_forever()
