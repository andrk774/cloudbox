"""Validate report examples with Python 3, PyYAML and jsonschema."""
from pathlib import Path
import json,yaml
from jsonschema import Draft202012Validator,RefResolver,FormatChecker
root=Path(__file__).resolve().parents[1]
doc=yaml.safe_load((root/'docs/api/document-format.openapi.yaml').read_text(encoding='utf-8'))
example=json.loads((root/'docs/api/document-report.example.json').read_text(encoding='utf-8'))
report=example.get('report',example)
validator=Draft202012Validator(doc['components']['schemas']['Report'],resolver=RefResolver.from_schema(doc),format_checker=FormatChecker())
validator.validate(report)
report['objects']={'tables':['Результаты'],'figures':['Схема'],'table_header_rows':2,'number_formulas':True}
report['book']={'number':2,'titles':['Методы','Результаты'],'first_page':50,'first_section':4,'first_table':9,'first_figure':8,'first_formula':7}
validator.validate(report)
report['book']['first_page']=-1
assert list(validator.iter_errors(report)), 'negative page offset accepted'
print(json.dumps({'base_example':True,'advanced_example':True,'negative_offset_rejected':True}))
