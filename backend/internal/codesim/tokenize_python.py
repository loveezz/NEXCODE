"""Extract normalized Python tokens for submission similarity."""

import keyword


def extract(code):
    _, _, tokens = parse(code)
    symbols = []
    for token in tokens:
        kind, value = token.type, token.string
        if kind == tokenize.OP or (kind == tokenize.NAME and keyword.iskeyword(value)):
            symbols.append(value)
        elif kind != tokenize.ENDMARKER:
            symbols.append(tokenize.tok_name[kind])
    return {"tokens": symbols}
