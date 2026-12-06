"use client";
import { useEffect, useState } from "react";
import { useSearchParams } from "next/navigation";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { exerciseHref } from "@/lib/runtime";
import {
  ArrowUpRight,
  ChevronRight,
  Code2,
  History as HistoryIcon,
  X,
} from "lucide-react";
import { api, date, send } from "@/lib/api";
import type {
  CodeSimilarity,
  EditorActivity,
  Submission,
  SubmissionPage,
} from "@/lib/types";
import { Empty, ErrorState, Loading, Status } from "./common";
import ReportView from "./report";
import SubmissionImage from "./submission-image";
import { useUser } from "./shell";
import { Button } from "./ui/button";
const similarityPercent = new Intl.NumberFormat("ru-RU", {
  style: "percent",
  maximumFractionDigits: 1,
});
type CodeReview = {
  status: "analyzed" | "insufficient_data" | "not_applicable";
  reason?: string;
  score: number;
  review_suggested: boolean;
  findings: { label: string; points: number; lines?: number[] }[];
};

function CodeReviewPanel({
  submissionId,
  reviewerId,
}: {
  submissionId: number;
  reviewerId: number;
}) {
  const { data, isPending, error, refetch } = useQuery({
    queryKey: ["code-review", reviewerId, submissionId],
    queryFn: ({ signal }) =>
      api<CodeReview>(`/teacher/submissions/${submissionId}/code-review`, {
        signal,
      }),
    retry: false,
  });
  if (isPending) return null;
  return (
    <section className="code-review-panel" aria-labelledby="code-review-title">
      <h4 id="code-review-title">Статический анализ кода</h4>
      {error ? (
        <p>
          Анализ временно недоступен.{" "}
          <Button size="sm" variant="ghost" onClick={() => refetch()}>
            Повторить
          </Button>
        </p>
      ) : data?.status === "not_applicable" ? (
        <p>Статический анализ применяется к решениям на Python.</p>
      ) : data?.status === "insufficient_data" ? (
        <p>
          {data.reason === "invalid_python"
            ? "Синтаксическая ошибка помешала анализу."
            : "Недостаточно данных для анализа."}
        </p>
      ) : data ? (
        <>
          <p>
            <strong>Баллы по правилам — {data.score}</strong>
            {data.review_suggested && " · Приоритет для ручного просмотра"}
          </p>
          <small>
            Баллы отражают совпадения с правилами. Авторство по ним определить
            нельзя.
          </small>
          <ul>
            {data.findings.map(({ label, points, lines }) => (
              <li key={label}>
                {label}
                {points !== 0 && (
                  <strong> · {points > 0 ? `+${points}` : points}</strong>
                )}
                {lines?.length ? (
                  <small> · Строки {lines.join(", ")}</small>
                ) : null}
              </li>
            ))}
          </ul>
        </>
      ) : null}
    </section>
  );
}

export default function HistoryView() {
  const { data: currentUser } = useUser();
  const canReview =
    currentUser?.role === "teacher" || currentUser?.role === "admin";
  const client = useQueryClient();
  const [feedback, setFeedback] = useState("");
  const [reviewError, setReviewError] = useState("");
  const [reviewing, setReviewing] = useState(false);
  const params = useSearchParams();
  const [selected, setSelected] = useState<number | null>(
    params.get("id") ? Number(params.get("id")) : null,
  );
  const [filter, setFilter] = useState("all");
  const [before, setBefore] = useState<number | null>(null);
  useEffect(() => {
    setFeedback("");
    setReviewError("");
  }, [selected]);
  const all = canReview && params.get("all") !== "0";
  const student = params.get("student");
  const exercise = params.get("exercise");
  useEffect(() => setBefore(null), [all, student, exercise]);
  const history = useQuery({
    queryKey: ["history", currentUser?.id, all, exercise, student, before],
    queryFn: () =>
      api<SubmissionPage>(
        `/submissions?all=${all ? "1" : "0"}&exercise_id=${exercise || ""}&student_id=${all ? student || "" : ""}&before=${before || ""}&limit=50`,
      ),
  });
  const detail = useQuery({
    queryKey: ["submission", selected],
    queryFn: () => api<Submission>(`/submissions/${selected}`),
    enabled: selected !== null,
    refetchInterval: (q) =>
      q.state.data &&
      ["running", "queued", "review"].includes(q.state.data.status)
        ? 1000
        : false,
  });
  const editorActivity = useQuery({
    queryKey: ["editor-activity", selected, currentUser?.id],
    queryFn: () =>
      api<{ activity: EditorActivity | null }>(
        `/teacher/submissions/${selected}/editor-activity`,
      ),
    enabled:
      canReview &&
      selected !== null &&
      ["check", "review"].includes(detail.data?.mode || "") &&
      !detail.data?.has_image,
  });
  const activity = canReview ? editorActivity.data?.activity : null;
  const similarity = useQuery({
    queryKey: ["code-similarity", selected, currentUser?.id],
    queryFn: () =>
      api<CodeSimilarity>(`/teacher/submissions/${selected}/similarity`),
    enabled:
      canReview &&
      selected !== null &&
      ["check", "review"].includes(detail.data?.mode || "") &&
      !detail.data?.has_image,
    refetchInterval: (query) =>
      query.state.data?.status === "pending" ? 1500 : false,
  });
  const comparison =
    canReview && similarity.data?.status === "analyzed"
      ? similarity.data
      : null;
  const visible = history.data?.submissions.filter(
    (s) =>
      filter === "all" ||
      (filter === "review"
        ? s.status === "review"
        : filter === "check"
          ? s.mode === "check" || s.mode === "review"
          : s.mode === "run"),
  );
  return (
    <div>
      <div className="page-heading">
        <div>
          <div className="eyebrow">КАЖДАЯ ПОПЫТКА ИМЕЕТ ЗНАЧЕНИЕ</div>
          <h1>История отправок</h1>
          <p>Решения, результаты тестов и замечания — в одном месте.</p>
        </div>
        <span className="semester">
          <HistoryIcon size={15} />
          {history.data?.submissions.length || 0} на странице
        </span>
      </div>
      <div className="history-filters">
        {[
          ["all", "Все отправки"],
          ["check", "Проверки"],
          ["review", "Ждут преподавателя"],
          ["run", "Запуски"],
        ].map(([v, label]) => (
          <button
            key={v}
            className={filter === v ? "selected" : ""}
            onClick={() => setFilter(v)}
          >
            {label}
          </button>
        ))}
      </div>
      {history.isPending ? (
        <Loading />
      ) : history.error ? (
        <ErrorState error={history.error} retry={() => history.refetch()} />
      ) : visible?.length ? (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Отправка / упражнение</th>
                {all && <th>Автор</th>}
                <th>Режим</th>
                <th>Результат</th>
                <th>Отправлено</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {visible.map((s) => (
                <tr key={s.id} onClick={() => setSelected(s.id)}>
                  <td>
                    <button
                      className="table-link"
                      onClick={() => setSelected(s.id)}
                    >
                      <span className="mono muted">#{s.id}</span>
                      <strong>{s.title}</strong>
                    </button>
                  </td>
                  {all && <td>{s.login}</td>}
                  <td>
                    <span className="mode-tag">
                      {s.mode === "run"
                        ? "Запуск"
                        : s.review
                          ? "Ручная проверка"
                          : "Автотесты"}
                    </span>
                  </td>
                  <td>
                    <Status status={s.status} />
                  </td>
                  <td className="muted">{date(s.created_at, true)}</td>
                  <td>
                    <ChevronRight size={15} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <Empty title="Пока нет отправок">
          Откройте упражнение и отправьте первое решение.
          <br />
          <Link className="text-link" href="/labs">
            К лабораторным
            <ArrowUpRight size={14} />
          </Link>
        </Empty>
      )}
      {(before || history.data?.next_before) && (
        <div className="journal-pagination">
          {before && (
            <Button
              variant="secondary"
              size="sm"
              onClick={() => setBefore(null)}
            >
              К последним отправкам
            </Button>
          )}
          {!!history.data?.next_before && (
            <Button
              variant="secondary"
              size="sm"
              onClick={() => setBefore(history.data!.next_before)}
            >
              Предыдущие отправки
            </Button>
          )}
        </div>
      )}
      {selected !== null && (
        <div className="modal-backdrop" onClick={() => setSelected(null)}>
          <section
            className="modal history-modal"
            role="dialog"
            aria-modal="true"
            aria-label="Подробности отправки"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="modal-title">
              <div>
                <small>ОТПРАВКА #{selected}</small>
                <h2>{detail.data?.title || "Загрузка…"}</h2>
              </div>
              <button
                className="icon-button"
                onClick={() => setSelected(null)}
                aria-label="Закрыть"
              >
                <X size={21} />
              </button>
            </div>
            {detail.isPending ? (
              <Loading />
            ) : detail.error ? (
              <ErrorState error={detail.error} retry={() => detail.refetch()} />
            ) : (
              detail.data && (
                <>
                  <div className="submission-meta">
                    <Status status={detail.data.status} />
                    <span>{date(detail.data.created_at, true)}</span>
                    <Button asChild size="sm" variant="secondary">
                      <Link href={exerciseHref(detail.data.exercise_id)}>
                        <Code2 size={14} />
                        Открыть упражнение
                      </Link>
                    </Button>
                  </div>
                  <h4>Решение</h4>
                  {detail.data.has_image ? (
                    <SubmissionImage key={detail.data.id} id={detail.data.id} />
                  ) : (
                    <pre className="source-code">{detail.data.code}</pre>
                  )}
                  {activity && (
                    <details className="editor-activity-summary">
                      <summary>Сводка правок редактора</summary>
                      <p>
                        Правок {activity.edits}, вставок {activity.pastes},
                        отмен {activity.undos}, повторов {activity.redos}.
                        Активные интервалы заняли {activity.active_seconds} с.
                      </p>
                      <p>
                        Добавлено {activity.added_units} и удалено{" "}
                        {activity.removed_units} единиц UTF-16.
                      </p>
                      <small>
                        Счётчики сообщены браузером и описывают только
                        наблюдаемую работу в редакторе. Они не устанавливают
                        происхождение кода.
                      </small>
                    </details>
                  )}
                  {comparison && (
                    <details className="editor-activity-summary">
                      <summary>Токенное сходство решений</summary>
                      <p>
                        Сравнено решений по этой задаче — {comparison.compared}.
                      </p>
                      <small>
                        Общие отпечатки встречаются в шаблонах и типовых
                        решениях. Сходство не устанавливает факт заимствования.
                      </small>
                      {comparison.matches.length > 0 && (
                        <ul>
                          {comparison.matches.map((match) => (
                            <li key={match.submission_id}>
                              <Button
                                variant="ghost"
                                size="sm"
                                onClick={() => setSelected(match.submission_id)}
                              >
                                Отправка №{match.submission_id}
                              </Button>
                              {" · "}
                              {match.shared_fingerprints} общих отпечатков
                              {" · "}
                              {similarityPercent.format(match.containment)} от
                              меньшего набора
                            </li>
                          ))}
                        </ul>
                      )}
                    </details>
                  )}
                  {canReview &&
                    ["check", "review"].includes(detail.data.mode) &&
                    !detail.data.has_image && (
                      <CodeReviewPanel
                        submissionId={selected}
                        reviewerId={currentUser.id}
                      />
                    )}
                  {canReview && detail.data.report.review === "pending" && (
                    <div className="review-form">
                      <label>
                        Комментарий преподавателя
                        <textarea
                          aria-label="Комментарий преподавателя"
                          value={feedback}
                          onChange={(event) => setFeedback(event.target.value)}
                          maxLength={4000}
                          rows={3}
                        />
                      </label>
                      {reviewError && (
                        <p role="alert" className="form-error">
                          {reviewError}
                        </p>
                      )}
                      <div>
                        {[
                          ["passed", "Зачесть"],
                          ["revision", "На доработку"],
                        ].map(([status, label]) => (
                          <Button
                            key={status}
                            disabled={reviewing}
                            variant={
                              status === "passed" ? "default" : "secondary"
                            }
                            onClick={async () => {
                              setReviewing(true);
                              setReviewError("");
                              try {
                                await send(
                                  "/teacher/submissions/" +
                                    selected +
                                    "/review",
                                  { status, feedback },
                                  "PATCH",
                                );
                                await Promise.all(
                                  [
                                    "submission",
                                    "history",
                                    "catalog",
                                    "students",
                                    "exercise-review",
                                  ].map((key) =>
                                    client.invalidateQueries({
                                      queryKey: [key],
                                    }),
                                  ),
                                );
                              } catch (error) {
                                setReviewError((error as Error).message);
                              } finally {
                                setReviewing(false);
                              }
                            }}
                          >
                            {label}
                          </Button>
                        ))}
                      </div>
                    </div>
                  )}
                  <ReportView
                    report={detail.data.report}
                    mode={detail.data.report.run_mode || detail.data.mode}
                  />
                </>
              )
            )}
          </section>
        </div>
      )}
    </div>
  );
}
