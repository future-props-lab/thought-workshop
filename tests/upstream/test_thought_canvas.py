from xml.etree.ElementTree import fromstring
import pytest
from fpl_thought.business.canvas_export import canvas_svg, wrapped_lines
from fpl_thought.business.schemas.document import document_text, file_ids, safe_link, validate_document

def test_version_two_geometry_and_text_matches_web_projection():
    value = scene()
    value['sceneVersion'] = 2
    value['elements'][0].update(x=10000, y=-4000, fontSize=20, textAlign='left')
    value['elements'][1].update(x=10240, y=-3800, width=80, height=120)
    value['edges'][0].update(sourceAnchor='bottom', targetAnchor='top')
    svg = fromstring(canvas_svg(value, {}))
    assert svg.attrib['viewBox'] == '9976 -4024 368 368'
    ns = {'s': 'http://www.w3.org/2000/svg'}
    edge = next((item for item in svg.findall('s:path', ns) if 'marker-end' in item.attrib))
    assert edge.attrib['d'] == 'M10080.0,-3920 V-3860.0 H10280.0 V-3800'
    assert svg.find(".//s:text[@font-size='20']", ns) is not None

def scene(asset_id=None):
    result = {'sceneVersion': 1, 'title': '系统信息图', 'elements': [{'id': 'a', 'kind': 'rounded', 'x': 0, 'y': 0, 'width': 160, 'height': 80, 'text': '请求入口', 'fill': '#effaf8', 'stroke': '#365f62'}, {'id': 'b', 'kind': 'icon', 'icon': 'database', 'x': 240, 'y': 0, 'width': 160, 'height': 80, 'text': '持久化', 'fill': '#ffffff', 'stroke': '#365f62'}], 'edges': [{'id': 'e', 'source': 'a', 'target': 'b', 'label': '版本检查', 'arrow': True, 'style': 'step'}]}
    if asset_id:
        result['elements'].append({'id': 'pic', 'kind': 'image', 'assetId': asset_id, 'x': 80, 'y': 140, 'width': 240, 'height': 160, 'text': '说明图片', 'fill': '#ffffff', 'stroke': '#365f62'})
    return result

def document(value):
    return {'type': 'doc', 'content': [{'type': 'canvas', 'attrs': {'scene': value}}]}

@pytest.mark.parametrize('url,allowed', [('/apps/thought-workshop/official-knowledge-bases/technical-principles', True), ('/apps/thought-workshop/official-knowledge-bases/technical-principles/documents/overview', True), ('https://example.com/guide', True), ('/apps/thought-workshop/knowledge-bases/private', False), ('//example.com/guide', False), ('/apps/thought-workshop/official-knowledge-bases/../private', False), ('javascript:alert(1)', False)])
def test_official_source_links_allow_only_registered_root_relative_shape(url, allowed):
    assert safe_link(url) is allowed

def test_canvas_projection_and_inert_svg_geometry():
    value = scene('managed-image')
    value['title'] = '<script>alert("title")</script>'
    value['elements'][0]['text'] = '<img onerror="alert(1)">'
    value['elements'].append({'id': 'frame', 'kind': 'frame', 'x': -20, 'y': -20, 'width': 480, 'height': 360, 'text': '分区', 'fill': '#eeeeee', 'stroke': '#223344'})
    value['elements'][0]['parentId'] = 'frame'
    doc = validate_document(document(value))
    assert file_ids(doc) == {'managed-image'}
    assert '版本检查' in document_text(doc) and '说明图片' in document_text(doc)
    rendered = canvas_svg(value, {'managed-image': 'assets/managed-image.png'})
    svg = fromstring(rendered)
    ns = {'s': 'http://www.w3.org/2000/svg'}
    assert svg.attrib['viewBox'] == '-44 -44 528 408'
    assert svg.find('s:title', ns).text == value['title']
    assert len(svg.findall('.//s:image', ns)) == 1
    assert svg.find('.//s:image', ns).attrib['href'] == 'assets/managed-image.png'
    assert not svg.findall('.//s:script', ns) and (not svg.findall('.//s:foreignObject', ns))
    assert '<script>' not in rendered and 'onerror=' not in ' '.join(svg.attrib)
    assert 'stroke-dasharray="6 4"' in rendered
    assert 'd="M160,40.0 H200.0 V40.0 H240"' in rendered
    assert value['elements'][0]['x'] == 0

def test_canvas_text_uses_shared_width_contrast_and_visible_line_centering():
    assert wrapped_lines('ABC中D\n\n😀E', 55) == ['ABC', '中D', '', '😀E']
    assert wrapped_lines('中文A', 20) == ['中', '文', 'A']
    value = scene()
    element = value['elements'][0]
    element.update(text='第一行\n第二行\n第三行\n第四行', width=160, height=60, fill='#111111')
    svg = fromstring(canvas_svg(value, {}))
    ns = {'s': 'http://www.w3.org/2000/svg'}
    text = svg.find('s:g/s:text', ns)
    assert text.attrib['fill'] == '#ffffff'
    assert [node.text for node in text] == ['第一行', '第二行']
    assert [float(node.attrib['y']) for node in text] == [25, 45]
    element['kind'] = 'frame'
    svg = fromstring(canvas_svg(value, {}))
    assert svg.find('s:g/s:text', ns).attrib['fill'] == '#20383d'
