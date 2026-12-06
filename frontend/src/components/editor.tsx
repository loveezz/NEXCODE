"use client";
import { useCallback, useEffect, useRef, useState } from "react";
import dynamic from "next/dynamic";
import { loader, type OnMount } from "@monaco-editor/react";
import type { editor } from "monaco-editor";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { AnimatePresence, motion } from "framer-motion";
import {
  ArrowLeft,
  Check,
  CheckCheck,
  ChevronRight,
  Clock3,
  Cloud,
  Code2,
  History,
  Loader2,
  MemoryStick,
  Play,
  RotateCcw,
  Terminal,
} from "lucide-react";
import { api, send } from "@/lib/api";
import type {
  Exercise,
  ExerciseExample,
  ExerciseReview,
  Submission,
} from "@/lib/types";
import { useEditorStore } from "@/lib/editor-store";
import { EditorActivityTracker } from "@/lib/editor-activity";
import { useTheme } from "./providers";
import { useUser } from "./shell";
import { Empty, ErrorState, Loading, Status } from "./common";
import { Button } from "./ui/button";
import ReportView from "./report";
import LabClock from "./lab-clock";
import SubmissionImage from "./submission-image";
import { basePath, isPreview } from "@/lib/runtime";
const Monaco = dynamic(() => import("@monaco-editor/react"), {
  ssr: false,
  loading: () => <Loading text="Загрузка редактора…" />,
});
loader.config({ paths: { vs: `${basePath}/monaco/vs` } });
const maxCodeBytes = 64 * 1024;
const maxStdinBytes = 32 * 1024;
const maxImageBytes = 8 * 1024 * 1024;
const encoder = new TextEncoder();
const exceedsByteLimit = (value: string, limit: number) =>
  value.length > limit || encoder.encode(value).byteLength > limit;
const isBlank = (value: string) => !/[^\p{White_Space}]/u.test(value);
const draftWrites = new Map<string, Promise<void>>();

export default function ExerciseEditor({ exerciseId }: { exerciseId: number }) {
  const client = useQueryClient();
  const theme = useTheme();
  const { data: user } = useUser();
  const draftKey = `${user?.id}:${exerciseId}`;
  const { code, setCode, initialize } = useEditorStore();
  const exercise = useQuery({
    queryKey: ["exercise", exerciseId],
    queryFn: () =>
      api<{
        exercise: Exercise;
        example: ExerciseExample;
      }>(`/exercises/${exerciseId}`),
  });
  const draft = useQuery({
    queryKey: ["draft", draftKey],
    queryFn: async ({ signal }) => {
      await draftWrites.get(draftKey);
      return api<{ code: string; exists: boolean }>(
        `/exercises/${exerciseId}/draft`,
        { signal },
      );
    },
    staleTime: 0,
  });
  const [ready, setReady] = useState(false);
  const [stdin, setStdin] = useState("");
  const [saving, setSaving] = useState("saved");
  const [draftError, setDraftError] = useState("");
  const [submitError, setSubmitError] = useState("");
  const [showMissingCode, setShowMissingCode] = useState(false);
  const [sending, setSending] = useState(false);
  const [submissionNotice, setSubmissionNotice] = useState("");
  const [image, setImage] = useState<File>();
  const [imageURL, setImageURL] = useState("");
  const [imageError, setImageError] = useState("");
  const imageInput = useRef<HTMLInputElement>(null);
  const imageTask = exercise.data?.exercise.kind === "image";
  const review = useQuery({
    queryKey: ["exercise-review", user?.id, exerciseId],
    queryFn: () => api<ExerciseReview>("/exercises/" + exerciseId + "/review"),
    enabled: !isPreview && !!exercise.data && !!user,
    refetchInterval: 10000,
  });
  useEffect(() => {
    if (!image) {
      setImageURL("");
      return;
    }
    const url = URL.createObjectURL(image);
    setImageURL(url);
    return () => URL.revokeObjectURL(url);
  }, [image]);
  const [jobId, setJobId] = useState<number | null>(null);
  const [confirmReset, setConfirmReset] = useState(false);
  const [tab, setTab] = useState<"result" | "input">("result");
  const [shareActivity, setShareActivity] = useState(false);
  const blockCodePaste =
    user?.role === "student" &&
    !imageTask &&
    exercise.data?.exercise.kind !== "written";
  const codeTooLarge = exceedsByteLimit(code, maxCodeBytes);
  const stdinTooLarge = exceedsByteLimit(stdin, maxStdinBytes);
  const lastSaved = useRef("");
  const pendingValue = useRef<string | null>(null);
  const initialized = useRef(false);
  const latestCode = useRef("");
  const latestReady = useRef(false);
  const action = useRef<() => void>(() => {});
  const submitInFlight = useRef(false);
  const editorRef = useRef<editor.IStandaloneCodeEditor | null>(null);
  const monacoRef = useRef<Parameters<OnMount>[1] | null>(null);
  const lastHandled = useRef<number | null>(null);
  const activity = useRef<EditorActivityTracker | null>(null);
  const job = useQuery({
    queryKey: ["submission", jobId],
    queryFn: () => api<Submission>(`/submissions/${jobId}`),
    enabled: jobId !== null,
    refetchInterval: (query) =>
      query.state.data &&
      !["queued", "running"].includes(query.state.data.status)
        ? false
        : 700,
  });
  const busy =
    sending ||
    (jobId !== null &&
      !job.isError &&
      (!job.data || ["queued", "running"].includes(job.data.status)));
  useEffect(() => {
    if (
      !initialized.current &&
      exercise.data &&
      draft.data &&
      draft.isFetchedAfterMount &&
      !draft.isError
    ) {
      const value = draft.data.exists
        ? draft.data.code
        : exercise.data.exercise.template;
      initialize(exerciseId, value);
      lastSaved.current = value;
      latestCode.current = value;
      setStdin(exercise.data.example.stdin);
      setReady(true);
      initialized.current = true;
    }
  }, [
    exercise.data,
    draft.data,
    draft.isFetchedAfterMount,
    draft.isError,
    exerciseId,
    initialize,
  ]);
  latestCode.current = code;
  latestReady.current = ready;
  const save = useCallback(
    (value: string, leaving = false) => {
      if (isPreview || exceedsByteLimit(value, maxCodeBytes)) return;
      setSaving("saving");
      setDraftError("");
      pendingValue.current = value;
      const body = JSON.stringify({ code: value });
      const request: Promise<void> = (
        draftWrites.get(draftKey) ?? Promise.resolve()
      )
        .then(() =>
          api(`/exercises/${exerciseId}/draft`, {
            method: "PUT",
            body,
            keepalive: leaving && !exceedsByteLimit(body, 64 * 1024),
          }),
        )
        .then(() => {
          lastSaved.current = value;
          if (
            latestCode.current === value &&
            draftWrites.get(draftKey) === request
          ) {
            setSaving("saved");
            setDraftError("");
          }
          client.invalidateQueries({ queryKey: ["catalog"] });
        })
        .catch((e) => {
          if (draftWrites.get(draftKey) === request) {
            setSaving("error");
            setDraftError(e.message);
          }
        })
        .finally(() => {
          if (draftWrites.get(draftKey) === request) {
            draftWrites.delete(draftKey);
            pendingValue.current = null;
          }
        });
      draftWrites.set(draftKey, request);
    },
    [draftKey, exerciseId, client],
  );
  useEffect(() => {
    if (isPreview || !ready || codeTooLarge) return;
    if (code === (pendingValue.current ?? lastSaved.current)) {
      if (pendingValue.current === null) {
        setSaving("saved");
        setDraftError("");
      }
      return;
    }
    setSaving("waiting");
    const timer = setTimeout(() => {
      save(code);
    }, 2000);
    return () => clearTimeout(timer);
  }, [code, codeTooLarge, ready, save]);
  useEffect(
    () => () => {
      if (
        !isPreview &&
        latestReady.current &&
        latestCode.current !== (pendingValue.current ?? lastSaved.current) &&
        !exceedsByteLimit(latestCode.current, maxCodeBytes)
      ) {
        save(latestCode.current, true);
      }
    },
    [save],
  );
  useEffect(() => {
    if (
      !job.data ||
      ["queued", "running"].includes(job.data.status) ||
      lastHandled.current === job.data.id
    )
      return;
    lastHandled.current = job.data.id;
    client.invalidateQueries({ queryKey: ["catalog"] });
    client.invalidateQueries({ queryKey: ["history"] });
  }, [job.data, client]);
  useEffect(() => {
    const model = editorRef.current?.getModel();
    const monaco = monacoRef.current;
    if (model && monaco)
      monaco.editor.setModelMarkers(
        model,
        "ruff",
        (job.data?.report.lint || []).map((l) => ({
          startLineNumber: l.location.row,
          startColumn: l.location.column,
          endLineNumber: l.location.row,
          endColumn: l.location.column + 1,
          message: `${l.code}: ${l.message}`,
          severity: monaco.MarkerSeverity.Warning,
        })),
      );
  }, [job.data]);
  async function execute(mode: "run" | "sample" | "submit") {
    if (submitInFlight.current || busy || !ready || isPreview) return;
    const currentCode = useEditorStore.getState().code;
    const sendingForReview = mode === "submit";
    setSubmitError("");
    setSubmissionNotice("");
    setShowMissingCode(!imageTask && isBlank(currentCode));
    if (imageTask) {
      if (!image || imageError || !sendingForReview) return;
    } else if (
      isBlank(currentCode) ||
      exceedsByteLimit(currentCode, maxCodeBytes)
    ) {
      return;
    }
    if (mode === "sample" && stdinTooLarge) return;
    submitInFlight.current = true;
    setSending(true);
    if (!sendingForReview) setTab("result");
    const path = "/exercises/" + exerciseId;
    try {
      if (!sendingForReview) {
        const out = await send<{ id: number }>(path + "/run", {
          code: currentCode,
          ...(mode === "sample" ? { stdin } : {}),
        });
        setJobId(out.id);
      } else {
        setTab("result");
        const out = imageTask
          ? await api<{ id: number; reused?: boolean }>(path + "/submit", {
              method: "POST",
              headers: {
                "Content-Type": image?.type || "application/octet-stream",
              },
              body: image,
            })
          : await send<{ id: number; reused?: boolean }>(path + "/submit", {
              code: currentCode,
              editor_activity: activity.current?.snapshot(),
            });
        setSubmissionNotice(
          out.reused
            ? "Этот вариант уже на проверке."
            : "Работа отправлена преподавателю.",
        );
        if (imageTask) clearImage();
        await Promise.all([
          client.invalidateQueries({ queryKey: ["exercise-review"] }),
          client.invalidateQueries({ queryKey: ["catalog"] }),
          client.invalidateQueries({ queryKey: ["history"] }),
        ]);
      }
    } catch (e) {
      setSubmitError((e as Error).message);
    } finally {
      submitInFlight.current = false;
      setSending(false);
    }
  }

  function clearImage() {
    setImage(undefined);
    setImageError("");
    if (imageInput.current) imageInput.current.value = "";
  }

  function chooseImage(file?: File) {
    setImage(undefined);
    setImageError("");
    setSubmitError("");
    setSubmissionNotice("");
    if (!file) return;
    if (!/\.(png|jpe?g|webp)$/i.test(file.name)) {
      setImageError("Выберите файл PNG, JPG, JPEG или WEBP.");
    } else if (file.size > maxImageBytes || file.size === 0) {
      setImageError("Выберите изображение размером от 1 байта до 8 МБ.");
    } else {
      setImage(file);
      return;
    }
    if (imageInput.current) imageInput.current.value = "";
  }

  action.current = () => {
    if (
      exercise.data?.exercise.kind === "python" ||
      exercise.data?.exercise.kind === "python_review"
    ) {
      void execute("run");
    }
  };
  const mount: OnMount = (ed, monaco) => {
    editorRef.current = ed;
    monacoRef.current = monaco;
    ed.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.Enter, () =>
      action.current(),
    );
    const node = ed.getContainerDomNode();
    const blockInput = (event: Event) => {
      event.preventDefault();
      event.stopImmediatePropagation();
    };
    const blockPastedText = (event: InputEvent) => {
      if (event.inputType.startsWith("insertFromPaste")) blockInput(event);
    };
    if (blockCodePaste) {
      node.addEventListener("paste", blockInput, true);
      node.addEventListener("beforeinput", blockPastedText, true);
    }
    // Monaco's Paste action can read the clipboard without a DOM paste event.
    const paste = blockCodePaste
      ? monaco.editor.addCommand({
          id: "editor.action.clipboardPasteAction",
          run: () => ed.focus(),
        })
      : ed.onDidPaste(() => activity.current?.paste());
    const blur = ed.onDidBlurEditorWidget(() => activity.current?.pause());
    ed.onDidDispose(() => {
      paste.dispose();
      blur.dispose();
      node.removeEventListener("paste", blockInput, true);
      node.removeEventListener("beforeinput", blockPastedText, true);
      editorRef.current = null;
    });
  };
  if (exercise.isPending || draft.isPending)
    return <Loading text="Восстанавливаем рабочее пространство…" />;
  if (exercise.error || draft.error)
    return (
      <ErrorState
        error={exercise.error || draft.error}
        retry={() => {
          exercise.refetch();
          draft.refetch();
        }}
      />
    );
  if (!exercise.data || !ready) return <Loading />;
  const e = exercise.data.exercise;
  const written = e.kind === "written";
  const python = e.kind === "python" || e.kind === "python_review";
  const manual = e.kind !== "python";
  const codeError = codeTooLarge
    ? `${written ? "Письменный ответ" : "Код"} превышает 64 КБ.`
    : showMissingCode && isBlank(code)
      ? written
        ? "Введите письменный ответ."
        : "Введите код."
      : "";
  const saveStatus = codeTooLarge && !isPreview ? "error" : saving;
  const example = exercise.data.example;
  const inputFiles = Object.entries(example.files || {});
  const outputFiles = Object.entries(example.expected_files || {});
  const hasExample =
    !manual ||
    !!(
      example.stdin ||
      example.stdout ||
      inputFiles.length ||
      outputFiles.length
    );
  return (
    <div className="exercise-workspace">
      <div className="editor-heading">
        <div>
          <Link href="/labs">
            <ArrowLeft size={15} />К лабораторным
          </Link>
          <span>/</span>
          <strong>{e.title}</strong>
        </div>
        <Link href={`/history?exercise=${e.id}`}>
          <History size={15} />
          История решений
          <ChevronRight size={14} />
        </Link>
      </div>
      <div className="editor-grid">
        <section className="statement-panel">
          <div className="panel-title">
            <BookIcon />
            Условие задачи<span>#{String(e.id).padStart(3, "0")}</span>
          </div>
          <div className="statement-body">
            <span className="eyebrow">
              {imageTask
                ? "БЛОК-СХЕМА"
                : written
                  ? "ПИСЬМЕННАЯ РАБОТА"
                  : "PYTHON · " + e.difficulty.toUpperCase()}
            </span>
            <h1>{e.title}</h1>
            <p className="statement-text">{e.statement}</p>
            <LabClock labId={e.lab_id} exerciseId={e.id} />
            {!isPreview && (
              <section
                className="exercise-review"
                aria-label="Статус проверки"
                aria-live="polite"
              >
                {review.error ? (
                  <ErrorState
                    error={review.error}
                    retry={() => review.refetch()}
                  />
                ) : (
                  review.data && (
                    <>
                      <div>
                        <Status status={review.data.status} />
                        <strong>
                          {review.data.grade
                            ? "Оценка " + review.data.grade + " из 5"
                            : "Максимум " + review.data.max_grade + " из 5"}
                        </strong>
                      </div>
                      {review.data.return_reason && (
                        <p>Причина возврата · {review.data.return_reason}</p>
                      )}
                      {review.data.status === "passed" &&
                        review.data.feedback && <p>{review.data.feedback}</p>}
                      {review.data.id && (
                        <Link
                          className="text-link"
                          href={
                            "/history?all=0&id=" +
                            review.data.id +
                            "&exercise=" +
                            e.id
                          }
                        >
                          Открыть отправку
                        </Link>
                      )}
                    </>
                  )
                )}
              </section>
            )}
            {python && (
              <div className="limits">
                <span>
                  <Clock3 size={14} />
                  {e.timeout_ms / 1000} с
                </span>
                <span>
                  <MemoryStick size={14} />
                  {e.memory_mb} МБ
                </span>
                <span>
                  <CheckCheck size={14} />
                  {manual
                    ? "Проверка преподавателем"
                    : e.test_count + " тестов"}
                </span>
              </div>
            )}
            {python && (
              <>
                {!isPreview && (
                  <div className="editor-activity-option">
                    <label>
                      <input
                        type="checkbox"
                        checked={shareActivity}
                        aria-describedby="editor-activity-note"
                        onChange={(event) => {
                          const enabled = event.target.checked;
                          activity.current = enabled
                            ? new EditorActivityTracker()
                            : null;
                          setShareActivity(enabled);
                        }}
                      />
                      Передать преподавателю сводку правок
                    </label>
                    <small id="editor-activity-note">
                      При сдаче отправляются счётчики правок без их содержимого.
                      Сводка не влияет на оценку.
                    </small>
                  </div>
                )}
                {hasExample && (
                  <>
                    <h3>Пример ввода и вывода</h3>
                    {manual && (
                      <p className="example-note">
                        Один из возможных вариантов.
                      </p>
                    )}
                    <dl className="example">
                      <div>
                        <dt>Ввод</dt>
                        <dd>
                          <pre>{example.stdin || "Без ввода"}</pre>
                        </dd>
                        {inputFiles.map(([name, content]) => (
                          <dd key={name}>
                            <details className="example-file">
                              <summary>Исходный файл {name}</summary>
                              <pre>{content || "(пустой файл)"}</pre>
                            </details>
                          </dd>
                        ))}
                      </div>
                      <div>
                        <dt>Вывод</dt>
                        <dd>
                          <pre>{example.stdout || "Нет вывода в консоль"}</pre>
                        </dd>
                        {outputFiles.map(([name, content]) => (
                          <dd key={name}>
                            <details className="example-file">
                              <summary>Файл результата {name}</summary>
                              <pre>{content || "(пустой файл)"}</pre>
                            </details>
                          </dd>
                        ))}
                      </div>
                    </dl>
                  </>
                )}
                <div className="statement-note">
                  <Code2 size={18} />
                  <p>
                    {manual
                      ? "Выбирайте данные и оформление по условию; используйте запуск для самопроверки."
                      : "Соблюдайте указанный формат ввода и вывода. Для файловых задач используйте учебные файлы."}
                  </p>
                </div>
                <details className="sandbox-note">
                  <summary>Об окружении</summary>
                  <p>
                    Python 3.12. Доступны math, random, re, statistics,
                    collections, itertools, functools, string, decimal,
                    fractions, datetime, json, heapq, bisect, operator, array.
                    Доступны учебные файлы через open(), os.path.exists() и
                    pathlib.Path. Файлы сервера, сеть и запуск процессов
                    недоступны.
                  </p>
                </details>
              </>
            )}
          </div>
        </section>
        {imageTask ? (
          <section className="code-panel image-answer">
            <div className="code-panel-toolbar">
              <span>Изображение блок-схемы</span>
            </div>
            <div className="image-answer-body">
              <label className="image-input">
                {image ? "Заменить изображение" : "Фото или скриншот"}
                <small>PNG, JPG, JPEG, WEBP · до 8 МБ</small>
                <input
                  ref={imageInput}
                  type="file"
                  accept=".png,.jpg,.jpeg,.webp"
                  onChange={(event) => chooseImage(event.target.files?.[0])}
                  disabled={
                    isPreview || busy || review.data?.status === "passed"
                  }
                />
              </label>
              {image && imageURL && !imageError && (
                <figure className="image-draft">
                  <img
                    src={imageURL}
                    alt="Предпросмотр загруженного изображения"
                    onError={() =>
                      setImageError(
                        "Не удалось открыть изображение. Выберите другой файл.",
                      )
                    }
                  />
                  <figcaption>{image.name}</figcaption>
                </figure>
              )}
              {image && (
                <Button
                  variant="secondary"
                  onClick={clearImage}
                  disabled={busy}
                >
                  Удалить изображение
                </Button>
              )}
              {(imageError || submitError) && (
                <p className="form-error" role="alert">
                  {imageError || submitError}
                </p>
              )}
              {submissionNotice && <p role="status">{submissionNotice}</p>}
              <Button
                onClick={() => execute("submit")}
                disabled={
                  busy ||
                  isPreview ||
                  !imageURL ||
                  !image ||
                  !!imageError ||
                  review.data?.status === "passed"
                }
              >
                <CheckCheck size={16} /> Отправить на проверку
              </Button>
              {review.data?.has_image && review.data.id && (
                <section className="submitted-image">
                  <h3>Последнее отправленное изображение</h3>
                  <SubmissionImage key={review.data.id} id={review.data.id} />
                </section>
              )}
              {draft.data?.exists && draft.data.code && (
                <details className="legacy-answer">
                  <summary>Прежний текстовый черновик</summary>
                  <pre>{draft.data.code}</pre>
                </details>
              )}
            </div>
          </section>
        ) : (
          <section className="code-panel">
            <div className="code-panel-toolbar">
              <span>
                <span className="python-dot" />
                {written ? "Ответ.md" : "main.py"}
              </span>
              <div>
                <small className={saveStatus === "error" ? "save-error" : ""}>
                  {saveStatus === "saved" ? (
                    <Check size={12} />
                  ) : (
                    <Cloud size={12} />
                  )}
                  {isPreview
                    ? "Просмотр без сохранения"
                    : saveStatus === "saved"
                      ? "Черновик сохранён"
                      : saveStatus === "error"
                        ? "Не сохранён"
                        : "Сохранение…"}
                </small>
                <button
                  aria-label="Сбросить код"
                  className="icon-button"
                  onClick={() => setConfirmReset(true)}
                >
                  <RotateCcw size={15} />
                </button>
              </div>
            </div>
            <div className="monaco-wrap">
              <Monaco
                height="100%"
                language={written ? "markdown" : "python"}
                path={`exercise-${exerciseId}.py`}
                value={code}
                onChange={(value, event) => {
                  if (editorRef.current?.hasTextFocus())
                    activity.current?.edit(event, performance.now());
                  setCode(value || "");
                }}
                theme={theme.dark ? "vs-dark" : "vs"}
                onMount={mount}
                options={{
                  ariaLabel: written
                    ? "Письменный ответ"
                    : blockCodePaste
                      ? "Редактор Python. Вставка кода отключена."
                      : "Редактор Python",
                  pasteAs: { enabled: !blockCodePaste },
                  fontSize: 16,
                  fontFamily: "Consolas, monospace",
                  lineHeight: 28,
                  minimap: { enabled: false },
                  padding: { top: 22, bottom: 20 },
                  scrollBeyondLastLine: false,
                  automaticLayout: true,
                  tabSize: 4,
                  insertSpaces: true,
                  wordWrap: "on",
                  renderLineHighlight: "gutter",
                  overviewRulerLanes: 0,
                  hideCursorInOverviewRuler: true,
                }}
              />
            </div>
            {codeError && (
              <div className="draft-error" role="alert">
                {codeError}
              </div>
            )}
            {!codeTooLarge && draftError && (
              <div className="draft-error" role="alert">
                {draftError}
                <button onClick={() => save(code)}>Повторить сохранение</button>
              </div>
            )}
            <div className="run-toolbar">
              <span>
                {written ? "Письменный ответ" : "Python 3.12"}
                {python && <small>Ctrl + Enter — запуск</small>}
                {blockCodePaste && <small>Вставка кода отключена</small>}
              </span>
              <div>
                {python && (
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={busy || isPreview}
                    onClick={() => execute("run")}
                  >
                    <Play size={14} />
                    Запустить
                  </Button>
                )}
                <Button
                  size="sm"
                  disabled={
                    busy || isPreview || review.data?.status === "passed"
                  }
                  onClick={() => execute("submit")}
                >
                  {busy ? (
                    <Loader2 size={15} className="spin" />
                  ) : (
                    <CheckCheck size={15} />
                  )}
                  Отправить на проверку
                </Button>
              </div>
            </div>
            <div className="console-panel">
              <div className="console-tabs">
                <button
                  className={tab === "result" ? "selected" : ""}
                  onClick={() => setTab("result")}
                >
                  <Terminal size={14} />
                  Результаты
                  {job.data?.mode === "check" &&
                  !manual &&
                  job.data.report.total ? (
                    <span>
                      {job.data.report.passed ?? 0}/{job.data.report.total}
                    </span>
                  ) : null}
                </button>
                {python && (
                  <button
                    className={tab === "input" ? "selected" : ""}
                    onClick={() => setTab("input")}
                  >
                    Входные данные
                  </button>
                )}
                <span>{manual ? "Проверка преподавателем" : "Автотесты"}</span>
              </div>
              <div className="console-body" aria-live="polite">
                {tab === "input" ? (
                  <div className="stdin-controls">
                    <label className="stdin-label">
                      Данные для отдельного запуска программы.
                      <textarea
                        aria-label="Стандартный ввод"
                        aria-invalid={stdinTooLarge}
                        aria-describedby={
                          stdinTooLarge ? "stdin-error" : undefined
                        }
                        value={stdin}
                        onChange={(e) => setStdin(e.target.value)}
                        spellCheck={false}
                      />
                    </label>
                    {stdinTooLarge && (
                      <div className="form-error" id="stdin-error" role="alert">
                        Входные данные превышают 32 КБ.
                      </div>
                    )}
                    <div className="stdin-actions">
                      {example.stdin && (
                        <Button
                          variant="secondary"
                          size="sm"
                          onClick={() => setStdin(example.stdin)}
                        >
                          Подставить пример
                        </Button>
                      )}
                      <Button
                        variant="secondary"
                        size="sm"
                        onClick={() => execute("sample")}
                        disabled={busy || isPreview || stdinTooLarge}
                      >
                        Запустить с этими данными
                      </Button>
                    </div>
                    {example.stdin && (
                      <Button
                        variant="secondary"
                        size="sm"
                        onClick={() => setStdin(example.stdin)}
                      >
                        Подставить пример
                      </Button>
                    )}
                  </div>
                ) : (
                  <>
                    {submitError && (
                      <div className="form-error" role="alert">
                        {submitError}
                      </div>
                    )}
                    {submissionNotice && (
                      <p role="status">{submissionNotice}</p>
                    )}
                    {job.error && (
                      <ErrorState
                        error={job.error}
                        retry={() => job.refetch()}
                      />
                    )}
                    {busy ? (
                      <div className="checking">
                        <Loader2 size={24} className="spin" />
                        <strong>
                          {job.data?.status === "running"
                            ? "Исполняем код в песочнице"
                            : "Ожидаем свободный исполнитель"}
                        </strong>
                        <p>Результат появится автоматически</p>
                      </div>
                    ) : job.data ? (
                      <ReportView
                        report={job.data.report}
                        mode={job.data.mode}
                      />
                    ) : (
                      <Empty
                        title={
                          isPreview
                            ? "Редактор доступен для просмотра"
                            : "Проверим вашу идею?"
                        }
                      >
                        <span>
                          {isPreview
                            ? "Запуск Python и сохранение решений появятся после подключения сервера."
                            : written
                              ? "Запишите ответ и сдайте его преподавателю."
                              : "Запустите программу или отправьте решение на проверку."}
                        </span>
                      </Empty>
                    )}
                  </>
                )}
              </div>
            </div>
          </section>
        )}
      </div>
      <AnimatePresence>
        {confirmReset && (
          <motion.div
            className="modal-backdrop"
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
          >
            <div
              role="dialog"
              aria-modal="true"
              aria-labelledby="reset-title"
              className="modal compact-modal"
            >
              <h2 id="reset-title">Вернуть исходный шаблон?</h2>
              <p>
                Текущий черновик будет заменён. История отправок сохранится.
              </p>
              <div className="modal-actions">
                <Button
                  variant="secondary"
                  onClick={() => setConfirmReset(false)}
                >
                  Отмена
                </Button>
                <Button
                  onClick={() => {
                    setCode(e.template);
                    setConfirmReset(false);
                  }}
                >
                  Сбросить код
                </Button>
              </div>
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}
function BookIcon() {
  return <Code2 size={16} />;
}
