"""Rule-based review of Python source. Points are applied once per rule."""

import keyword
import re
from collections import defaultdict
from itertools import groupby

FUNCTIONS = (ast.FunctionDef, ast.AsyncFunctionDef)
IMPORTS = (ast.Import, ast.ImportFrom)
LOOPS = (ast.For, ast.AsyncFor, ast.While, ast.ListComp, ast.SetComp, ast.DictComp, ast.GeneratorExp)
DOC_SECTIONS = re.compile(
    r"(?im)^\s*(?:(?:args|arguments|returns|yields)\s*:\s*$"
    r"|(?:parameters|returns|yields)[ \t]*\n[ \t]*-+"
    r"|:(?:param|type|return|returns|rtype)\b[^:\n]*:)"
)
OTHER_DOC_SECTIONS = re.compile(r"(?im)^\s*(?:raises[ \t]*:\s*$|raises[ \t]*\n[ \t]*-+|:raises\b[^:\n]*:)")
COMMENT_PHRASES = re.compile(
    r"^(?:ensure\b|handle edge cases?\b|initialize\b|check if\b|iterate through\b|"
    r"helper function\b|step\s+\d+\s*:|убедимся,\s*что\b|обработка граничного случая\b|"
    r"инициализируем\b|проходим по\b|вспомогательная функция\b|шаг\s+\d+\s*:)", re.I
)
TRIVIAL_LINE = re.compile(r"^\s*(?:for\s+\w+\s+in\b.*:|return\s+\w+\s*$|if\s+not\s+\w+\s*:)")
COMMENT_CODE = re.compile(r"^(?:[\w.]+\s*(?:[+\-*/]?=(?!=)|\()|(?:if|for|while|def|return)\s+)")
DEBUG = re.compile(r"^\s*(?:debug\b|отладк\w*\b|отладочн\w*\b)")
TYPING = {"List", "Dict", "Optional", "Tuple", "Any", "Union"}
BUILTIN_GENERICS = {"list", "dict", "tuple", "set", "frozenset", "type"}
COLLECTIONS = {"collections.Counter", "collections.defaultdict", "itertools.chain", "itertools.groupby"}
BUILTIN_IDIOMS = {"isinstance", "enumerate", "zip", "any", "all"}
GENERIC_EXCEPTIONS = {"Exception", "BaseException", "builtins.Exception", "builtins.BaseException"}
OPERATORS = {
    "=", ":=", "==", "!=", "<", ">", "<=", ">=", "+=", "-=", "*=", "/=", "//=", "%=",
    "**=", "<<=", ">>=", "&=", "|=", "^=", "@=", "->", "+", "-", "*", "/", "//",
    "%", "**", "<<", ">>", "&", "|", "^", "@",
}
UNARY_OR_UNPACKING = {"+", "-", "*", "**"}


def dotted_name(node):
    parts = []
    while isinstance(node, ast.Attribute):
        parts.append(node.attr)
        node = node.value
    if isinstance(node, ast.Name):
        return ".".join([node.id, *reversed(parts)])
    return ""


def matches_literal(node, value):
    return isinstance(node, ast.Constant) and type(node.value) is type(value) and node.value == value


def main_guard(node):
    if not isinstance(node, ast.If) or not isinstance(node.test, ast.Compare):
        return False
    test = node.test
    if len(test.ops) != 1 or not isinstance(test.ops[0], ast.Eq):
        return False
    first, second = test.left, test.comparators[0]
    return (dotted_name(first) == "__name__" and matches_literal(second, "__main__")
            or dotted_name(second) == "__name__" and matches_literal(first, "__main__"))


def commented_code(text):
    if not COMMENT_CODE.match(text) and text not in {"break", "continue", "pass", "return"}:
        return False
    try:
        body = ast.parse(text + ("\n    pass" if text.endswith(":") else "")).body
    except (SyntaxError, ValueError, RecursionError):
        return False
    return bool(body) and (
        not isinstance(body[0], ast.Expr) or isinstance(body[0].value, ast.Call)
    )


def style_violations(tokens, lines, body, standalone_comments):
    violations = set()
    previous = None
    brackets = 0
    fstrings = 0
    fstring_start = None
    needs_right_space = False
    for token in tokens:
        kind, value = token.type, token.string
        if kind == tokenize.INDENT and "\t" in value:
            violations.add(token.start[0])
        if kind == tokenize.FSTRING_START:
            if not fstrings:
                fstring_start = token.start
            fstrings += 1
        elif kind == tokenize.FSTRING_END:
            fstrings -= 1
            if not fstrings:
                token = token._replace(start=fstring_start)
        if fstrings or kind in {tokenize.INDENT, tokenize.DEDENT, tokenize.NL, tokenize.ENDMARKER}:
            continue
        if kind == tokenize.COMMENT:
            if value.strip() != "#" and not (token.start[0] == 1 and value.startswith("#!")):
                if not value.startswith("# ") or value.startswith(("#  ", "# \t")):
                    violations.add(token.start[0])
            continue
        same_line = previous is not None and previous.end[0] == token.start[0]
        separated = same_line and previous.end[1] < token.start[1]
        if same_line:
            if needs_right_space and not separated:
                violations.add(token.start[0])
            if separated and (previous.string in {"(", "[", "{"} or value in {")", "]", "}"}):
                violations.add(token.start[0])
        previous_is_operand = previous is not None and (
            previous.type in {tokenize.NUMBER, tokenize.STRING, tokenize.FSTRING_END}
            or previous.type == tokenize.NAME and (
                not keyword.iskeyword(previous.string)
                or previous.string in {"True", "False", "None"}
            )
            or previous.string in {")", "]", "}"}
        )
        needs_right_space = (
            value in OPERATORS
            and (value != "=" or brackets == 0)
            and (value not in UNARY_OR_UNPACKING or previous_is_operand)
            and not (value == "@" and not previous_is_operand)
        )
        if needs_right_space and same_line and not separated:
            violations.add(token.start[0])
        if value in {"(", "[", "{"}:
            brackets += 1
        elif value in {")", "]", "}"}:
            brackets -= 1
        previous = token
    for prior, node in zip(body, body[1:]):
        if not isinstance(node, FUNCTIONS):
            continue
        line = min([node.lineno, *(d.lineno for d in node.decorator_list)])
        first = line
        while first - 1 in standalone_comments:
            first -= 1
        if sum(not value.strip() for value in lines[prior.end_lineno:first - 1]) != 2:
            violations.add(line)
    return violations


def sorted_imports(body, lines):
    def names(node):
        if isinstance(node, ast.Import):
            return [(a.name, "") for a in node.names]
        module = "." * node.level + (node.module or "")
        return [(module, a.name) for a in node.names]

    def order(module):
        if module == "__future__":
            return 0
        if module.startswith("."):
            return 3
        return 1 if module.split(".")[0] in sys.stdlib_module_names else 2

    for is_import, nodes in groupby(body, key=lambda node: isinstance(node, IMPORTS)):
        if not is_import:
            continue
        entries = [(order(module), module.casefold(), name.casefold(), node.lineno, node.end_lineno)
                   for node in nodes for module, name in names(node)]
        keys = [entry[:3] for entry in entries]
        if len(keys) >= 2 and keys == sorted(keys) and all(
            prev[0] == cur[0] or any(not line.strip() for line in lines[prev[4]:cur[3] - 1])
            for prev, cur in zip(entries, entries[1:])
        ):
            yield entries[0][3]


def extract(source):
    code, tree, tokens = parse(source)
    if not tree.body or (len(tree.body) == 1 and ast.get_docstring(tree) is not None):
        return {"reason": "empty_code"}
    lines = code.split("\n")
    if lines[-1] == "":
        lines.pop()
    hits = defaultdict(set)
    standalone = set()
    debug_comments = set()
    for token in tokens:
        if token.type != tokenize.COMMENT:
            continue
        line, column = token.start
        text = token.string[1:].strip()
        if DEBUG.match(text.casefold()):
            debug_comments.add(line)
        if COMMENT_PHRASES.match(text):
            hits["comment_phrase"].add(line)
        if not token.line[:column].strip():
            standalone.add(line)
            if commented_code(text):
                hits["debug_code"].add(line)
            if line < len(lines) and column == len(lines[line]) - len(lines[line].lstrip()) and TRIVIAL_LINE.match(lines[line]):
                hits["trivial_comment"].add(line)

    aliases = {}
    for node in ast.walk(tree):
        if isinstance(node, ast.Import):
            for alias in node.names:
                aliases[alias.asname or alias.name.split(".")[0]] = alias.name if alias.asname else alias.name.split(".")[0]
        elif isinstance(node, ast.ImportFrom) and not node.level and node.module:
            for alias in node.names:
                aliases[alias.asname or alias.name] = f"{node.module}.{alias.name}"

    def qualified(node):
        name, dot, rest = dotted_name(node).partition(".")
        return aliases.get(name, name) + dot + rest

    def is_call(node, name):
        return isinstance(node, ast.Call) and qualified(node.func) in {name, f"builtins.{name}"}

    def record_modern_annotation(annotation):
        if annotation is None:
            return
        for part in ast.walk(annotation):
            if (isinstance(part, ast.BinOp) and isinstance(part.op, ast.BitOr)
                    or isinstance(part, ast.Subscript)
                    and qualified(part.value).removeprefix("builtins.") in BUILTIN_GENERICS):
                hits["modern_typing"].add(part.lineno)

    typed = []
    functions = 0
    stack = [(tree, False)]
    while stack:
        node, in_loop = stack.pop()
        if isinstance(node, (ast.Module, ast.ClassDef, *FUNCTIONS)):
            doc = ast.get_docstring(node)
            if doc:
                doc_line = node.body[0].lineno
                if DOC_SECTIONS.search(doc):
                    hits["structured_docstring"].add(doc_line)
                elif OTHER_DOC_SECTIONS.search(doc):
                    hits["exception_docstring"].add(doc_line)
        if isinstance(node, FUNCTIONS):
            record_modern_annotation(node.returns)
            args = node.args
            params = [*args.posonlyargs, *args.args, *args.kwonlyargs,
                      *filter(None, (args.vararg, args.kwarg))]
            functions += 1
            if node.returns is not None and all(arg.annotation is not None for arg in params):
                typed.append(node.lineno)
            first = node.body[1:] if ast.get_docstring(node) is not None else node.body
            if first and isinstance((guard := first[0]), ast.If):
                if (isinstance(guard.test, ast.UnaryOp) and isinstance(guard.test.op, ast.Not)
                        and isinstance(guard.test.operand, ast.Name)
                        and guard.test.operand.id in {arg.arg for arg in params}
                        and isinstance((early := guard.body[0]), ast.Return)
                        and isinstance(early.value, ast.List) and not early.value.elts):
                    hits["guard_clause"].add(guard.lineno)
        elif isinstance(node, (ast.arg, ast.AnnAssign)):
            record_modern_annotation(node.annotation)
        elif isinstance(node, ast.TypeAlias):
            hits["modern_typing"].add(node.lineno)
        elif isinstance(node, ast.ImportFrom) and node.module == "typing" and not node.level:
            if any(alias.name in TYPING for alias in node.names):
                hits["typing"].add(node.lineno)
        elif isinstance(node, (ast.Name, ast.Attribute)):
            name = qualified(node)
            if name.startswith("typing.") and name.removeprefix("typing.") in TYPING:
                hits["typing"].add(node.lineno)
            if name in {"pathlib.Path", "pathlib.PurePath", "pathlib.PosixPath", "pathlib.WindowsPath"}:
                hits["pathlib"].add(node.lineno)
            if isinstance(node, ast.Name) and isinstance(node.ctx, ast.Store) and not in_loop:
                if re.fullmatch(r"(?i:[a-z]|res|mas|spisok)", node.id):
                    hits["short_names"].add(node.lineno)
        elif isinstance(node, ast.NamedExpr):
            hits["walrus"].add(node.lineno)
        elif isinstance(node, ast.If):
            if main_guard(node) and node in tree.body:
                hits["main_guard" if len(lines) < 50 else "main_guard_long"].add(node.lineno)
            if (isinstance(node.test, ast.UnaryOp) and isinstance(node.test.op, ast.Not)
                    and is_call(node.test.operand, "isinstance")
                    and any(isinstance(stmt, ast.Raise) for stmt in node.body)):
                hits["guard_clause"].add(node.lineno)
        elif isinstance(node, ast.ExceptHandler) and node.type is not None:
            exceptions = node.type.elts if isinstance(node.type, ast.Tuple) else [node.type]
            if exceptions and all(qualified(exc) and qualified(exc) not in GENERIC_EXCEPTIONS for exc in exceptions):
                hits["specific_except"].add(node.lineno)
        elif isinstance(node, (ast.ListComp, ast.SetComp, ast.DictComp, ast.GeneratorExp)):
            children = ast.iter_child_nodes(node)
            if (len(node.generators) > 1 or any(g.ifs for g in node.generators)
                    or any(isinstance(child, (ast.ListComp, ast.SetComp, ast.DictComp, ast.GeneratorExp)) for child in children)):
                hits["comprehension"].add(node.lineno)
        elif isinstance(node, (ast.With, ast.AsyncWith)):
            if any(is_call(item.context_expr, "open") for item in node.items):
                hits["with_open"].add(node.lineno)
        elif isinstance(node, ast.Call):
            name = qualified(node.func)
            builtin = name.removeprefix("builtins.")
            if builtin in BUILTIN_IDIOMS:
                hits["builtins"].add(node.lineno)
            if builtin in {"any", "all", "sum"} and any(isinstance(arg, ast.GeneratorExp) for arg in node.args):
                hits["comprehension"].add(node.lineno)
            if (name in COLLECTIONS
                    or builtin == "enumerate" and (len(node.args) >= 2 and matches_literal(node.args[1], 1)
                        or any(k.arg == "start" and matches_literal(k.value, 1) for k in node.keywords))
                    or builtin == "zip" and any(k.arg == "strict" and matches_literal(k.value, True) for k in node.keywords)
                    or isinstance(node.func, ast.Attribute) and node.func.attr == "get"
                        and len(node.args) == 2 and matches_literal(node.args[1], 0)):
                hits["stdlib_idiom"].add(node.lineno)
            if is_call(node, "open") and any(
                k.arg == "encoding" and isinstance(k.value, ast.Constant) and isinstance(k.value.value, str)
                and k.value.value.casefold().replace("_", "-") in {"utf-8", "utf8"}
                for k in node.keywords
            ):
                hits["explicit_encoding"].add(node.lineno)
            if is_call(node, "range") and len(node.args) == 1 and is_call(node.args[0], "len"):
                hits["range_len"].add(node.lineno)
            if is_call(node, "print") and (node.lineno in debug_comments or node.lineno - 1 in debug_comments
                    or any(isinstance(arg, ast.Constant) and isinstance(arg.value, str) and DEBUG.match(arg.value.casefold())
                           for arg in node.args)):
                hits["debug_code"].add(node.lineno)
        in_loop = in_loop or isinstance(node, LOOPS)
        stack.extend((child, in_loop) for child in ast.iter_child_nodes(node))

    if functions:
        if len(typed) * 5 > functions * 4:
            hits["typed_functions"].update(typed)
        elif typed:
            hits["some_typed_functions"].update(typed)
    style = style_violations(tokens, lines, tree.body, standalone)
    if style:
        hits["style_violations"].update(style)
    else:
        hits["clean_style"].add(0)
    hits["sorted_imports"].update(sorted_imports(tree.body, lines))
    return {"hits": {rule: sorted(found)[:8] for rule, found in hits.items() if found}}
