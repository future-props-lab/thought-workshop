import pytest
from fpl_thought.business.multitable.formatting import format_value
from fpl_thought.business.multitable.schemas import FieldSpec

@pytest.mark.parametrize('pattern,expected', [('YYYY-MM-DD', '2026-10-04'), ('YYYY/MM/DD', '2026/10/04'), ('YYYY.MM.DD', '2026.10.04'), ('YYYY年M月D日', '2026年10月4日'), ('DD/MM/YYYY', '04/10/2026'), ('MM/DD/YYYY', '10/04/2026')])
def test_date_display_without_timezone(pattern, expected):
    field = FieldSpec(id='date', name='日期', type='date', position=1, config={'date_format': pattern})
    assert format_value(field, '2026-10-04') == expected

@pytest.mark.parametrize('value,places,grouping,expected', [(12345.6789, 2, True, '12,345.68'), (-1.235, 2, False, '-1.24'), (1e-07, None, True, '0.0000001'), (1e+30, 2, False, '1000000000000000000000000000000.00')])
def test_number_formatting_keeps_precision(value, places, grouping, expected):
    field = FieldSpec(id='number', name='数字', type='number', position=1, config={'decimal_places': places, 'use_grouping': grouping})
    assert format_value(field, value) == expected
