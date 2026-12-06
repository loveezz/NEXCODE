if __name__ == "__main__":
    if sys.version_info[:2] != (3, 12):
        raise RuntimeError("static analysis requires CPython 3.12")
    limit_process()
    data = sys.stdin.buffer.read(MAX_BYTES + 1)
    try:
        if len(data) > MAX_BYTES:
            result = {"reason": "input_limit"}
        else:
            result = extract(data.decode("utf-8"))
    except CannotParse as error:
        result = {"reason": str(error)}
    except UnicodeDecodeError:
        result = {"reason": "invalid_utf8"}
    except MemoryError:
        result = {"reason": "memory_limit"}
    print(json.dumps(result, separators=(",", ":")))
