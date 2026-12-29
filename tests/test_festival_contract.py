"""The public renderer gate must distinguish missing authority from a saved off choice."""

import json
from pathlib import Path
import unittest


PROTOCOL = Path(__file__).resolve().parents[1] / 'protocol' / 'v2'
PUBLIC = '/api/v1/media/festival-renderer'
ADMIN = '/api/v1/media/admin/site/festival-renderer'


class FestivalContractTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        api = json.loads((PROTOCOL / 'openapi.json').read_text(encoding='utf-8'))
        cls.paths = api['paths']
        cls.schemas = api['components']['schemas']
        cls.routes = json.loads((PROTOCOL / 'http-routes.json').read_text(encoding='utf-8'))

    def response(self, operation):
        response = operation['responses']['200']
        ref = response['content']['application/json']['schema']['$ref']
        schema = self.schemas[ref.removeprefix('#/components/schemas/')]
        self.assertFalse(schema['additionalProperties'])
        self.assertEqual(set(schema['required']), set(schema['properties']))
        return schema['properties']

    def test_public_renderer_is_anonymous_and_never_exposes_admin_fields(self):
        self.assertEqual(set(self.paths[PUBLIC]), {'get'})
        self.assertEqual([r['methods'] for r in self.routes if r['path'] == PUBLIC], [['GET']])
        op = self.paths[PUBLIC]['get']
        fields = self.response(op)
        self.assertEqual(op['security'], [])
        cache = op['responses']['200']['headers']['Cache-Control']
        self.assertIn('no-store', cache['description'])
        self.assertEqual(set(fields), {'trusted', 'enabled', 'revision', 'preparing', 'assets_ready', 'version'})
        self.assertEqual(set(fields['enabled']['type']), {'boolean', 'null'})
        self.assertEqual(set(fields['revision']['type']), {'integer', 'null'})
        self.assertEqual(fields['revision']['maximum'], 2**53 - 1)
        self.assertRegex('', fields['version']['pattern'])
        self.assertRegex('a' * 64, fields['version']['pattern'])
        self.assertNotRegex('a' * 16, fields['version']['pattern'])

    def test_admin_status_does_not_expand_the_write_contract(self):
        self.assertEqual(set(self.paths[ADMIN]), {'get', 'post'})
        self.assertEqual([set(r['methods']) for r in self.routes if r['path'] == ADMIN], [{'GET', 'POST'}])
        for op in self.paths[ADMIN].values():
            self.assertEqual(op['security'], [{'AdminSession': []}])
            fields = self.response(op)
            self.assertEqual(set(fields), {'trusted', 'enabled', 'revision', 'preparing', 'assets_ready',
                                           'effective', 'reason', 'updated_at'})
            self.assertEqual(set(fields['enabled']['type']), {'boolean', 'null'})
            self.assertEqual(set(fields['revision']['type']), {'integer', 'null'})
        save = self.paths[ADMIN]['post']
        self.assertTrue(any(p['name'] == 'X-CSRF-Token' and p['in'] == 'header' and p['required']
                            for p in save['parameters']))
        self.assertTrue({'400', '401', '403', '409', '503'} <= save['responses'].keys())
        body = save['requestBody']['content']['application/json']['schema']
        request = self.schemas[body['$ref'].removeprefix('#/components/schemas/')]
        self.assertFalse(request['additionalProperties'])
        self.assertEqual(set(request['properties']), {'enabled', 'revision'})
        self.assertEqual(set(request['required']), {'enabled', 'revision'})
        self.assertEqual(request['properties']['enabled']['type'], 'boolean')
        self.assertEqual(request['properties']['revision']['maximum'], 2**53 - 1)


if __name__ == '__main__':
    unittest.main()
