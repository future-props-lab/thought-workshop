from __future__ import annotations
import pytest

@pytest.mark.parametrize('content', [[{'type': 'listItem', 'content': [{'type': 'paragraph'}]}], [{'type': 'paragraph', 'content': [{'type': 'table'}]}], [{'type': 'bulletList', 'content': [{'type': 'paragraph'}]}], [{'type': 'taskList', 'content': [{'type': 'taskItem', 'content': [None]}]}], [{'type': 'codeBlock', 'content': [{'type': 'text', 'text': 'code', 'marks': [{'type': 'bold'}]}]}], [{'type': []}]])
def test_invalid_node_grammar_is_rejected(content):
    from fpl_thought.business.schemas.workshop import ThoughtNoteIn
    with pytest.raises(ValueError):
        ThoughtNoteIn(document={'type': 'doc', 'content': content})
