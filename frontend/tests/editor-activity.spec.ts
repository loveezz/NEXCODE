import { expect, test } from "@playwright/test";
import type { EditorActivity, Exercise, Submission } from "../src/lib/types";

test.skip(
  process.env.E2E_PREVIEW === "true",
  "Requires the regular editor configuration",
);

test("student code editor blocks paste and shares typed changes only after opt-in", async ({
  page,
  browser,
  baseURL,
}) => {
  const exercise: Exercise = {
    id: 77,
    lab_id: 1,
    title: "Учебное упражнение",
    statement: "Выведите целое число.",
    template: "print(1)",
    timeout_ms: 5000,
    memory_mb: 128,
    difficulty: "Базовый",
    position: 1,
    status: "not_started",
    test_count: 0,
    kind: "python_review",
  };
  const posted = new Map<
    number,
    { submission: Submission; activity?: EditorActivity }
  >();
  const exercisePath = `/api/exercises/${exercise.id}`;
  let studentAnalysisRequests = 0;
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/code-review")) {
      studentAnalysisRequests++;
      return route.fulfill({
        status: 403,
        json: { error: "Недостаточно прав" },
      });
    }
    if (path === "/api/auth/me")
      return route.fulfill({
        json: { id: 1, name: "Студент", role: "student" },
      });
    if (path === exercisePath)
      return route.fulfill({
        json: { exercise, example: { stdin: "", stdout: "" } },
      });
    if (path === exercisePath + "/draft")
      return route.fulfill({ json: { code: "", exists: false } });
    if (path === exercisePath + "/review")
      return route.fulfill({
        json: {
          status: posted.size ? "review" : "not_submitted",
          id: posted.size || undefined,
          returns: 0,
          max_grade: 5,
        },
      });
    if (path === "/api/labs/1/clock")
      return route.fulfill({ json: { active: true, elapsed_ms: 0 } });
    if (path === exercisePath + "/submit") {
      const body = route.request().postDataJSON();
      const previous = posted.get(posted.size);
      if (
        previous &&
        previous.submission.code === body.code &&
        JSON.stringify(previous.activity) ===
          JSON.stringify(body.editor_activity)
      ) {
        return route.fulfill({
          status: 202,
          json: { id: previous.submission.id, status: "review", reused: true },
        });
      }
      const id = posted.size + 1;
      posted.set(id, {
        activity: body.editor_activity,
        submission: {
          id,
          user_id: 1,
          exercise_id: exercise.id,
          code: body.code,
          title: exercise.title,
          mode: "review",
          status: "review",
          report: { review: "pending" },
          created_at: "2026-01-01T00:00:00Z",
        },
      });
      return route.fulfill({ status: 202, json: { id, status: "review" } });
    }
    const job = path.match(/^\/api\/submissions\/(\d+)$/);
    if (job)
      return route.fulfill({ json: posted.get(Number(job[1]))?.submission });
    if (path === "/api/submissions")
      return route.fulfill({ json: { submissions: [], next_before: 0 } });
    return route.fulfill({ json: [] });
  });
  await page.goto(`/exercise?id=${exercise.id}`);
  const checkbox = page.getByRole("checkbox", {
    name: "Передать преподавателю сводку правок",
  });
  await expect(checkbox).not.toBeChecked();
  const editor = page.locator(".monaco-editor");
  const check = page.getByRole("button", { name: "Отправить на проверку" });
  const submit = async () => {
    const response = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/submit"),
    );
    await check.click();
    const result = await response;
    expect(result.status()).toBe(202);
    return {
      id: (await result.json()).id as number,
      body: result.request().postDataJSON(),
    };
  };
  await expect(editor.locator(".view-lines")).toHaveText("print(1)");
  const privateAttempt = await submit();
  expect(privateAttempt.body.editor_activity).toBeUndefined();
  expect((await submit()).id).toBe(privateAttempt.id);
  await expect(page.getByText("Этот вариант уже на проверке.")).toBeVisible();

  await checkbox.check();
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.evaluate(() => navigator.clipboard.writeText("print(2)"));
  await editor.click({ position: { x: 130, y: 80 } });
  await page.keyboard.press("Control+a");
  await page.keyboard.press("Control+v");
  await expect(editor.locator(".view-lines")).toHaveText("print(1)");
  await page.keyboard.press("Shift+Insert");
  await expect(editor.locator(".view-lines")).toHaveText("print(1)");
  await editor.click({ button: "right", position: { x: 130, y: 80 } });
  await page.getByRole("menuitem", { name: "Paste", exact: true }).click();
  await expect(editor.locator(".view-lines")).toHaveText("print(1)");
  await editor.click({ position: { x: 130, y: 80 } });
  await page.keyboard.press("End");
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.press("Backspace");
  await page.keyboard.press("3");
  const shared = await submit();
  expect(shared.body.code).toBe("print(3)");
  const activity = shared.body.editor_activity as EditorActivity;
  expect(activity).toEqual({
    version: 1,
    edits: 2,
    pastes: 0,
    undos: 0,
    redos: 0,
    added_units: 1,
    removed_units: 1,
    active_seconds: expect.any(Number),
  });
  const staff = await browser.newContext({ baseURL });
  try {
    const automatic: Submission = {
      ...posted.get(shared.id)!.submission,
      id: 500,
      title: "Упражнение с автотестами",
      status: "passed",
      mode: "check",
      report: { passed: 1, total: 1 },
    };
    await staff.route("**/api/**", async (route) => {
      const url = new URL(route.request().url());
      const path = url.pathname;
      if (path === "/api/auth/me")
        return route.fulfill({
          json: { id: 2, name: "Администратор", role: "admin" },
        });
      const job = path.match(/^\/api\/submissions\/(\d+)$/);
      if (job) {
        const id = Number(job[1]);
        return route.fulfill({
          json: id === automatic.id ? automatic : posted.get(id)?.submission,
        });
      }
      if (path === "/api/submissions") {
        return route.fulfill({
          json: {
            submissions:
              url.searchParams.get("all") === "1"
                ? [
                    {
                      ...automatic,
                      review: undefined,
                      code: undefined,
                      report: undefined,
                    },
                  ]
                : [],
            next_before: 0,
          },
        });
      }
      const summary = path.match(
        /^\/api\/teacher\/submissions\/(\d+)\/editor-activity$/,
      );
      if (summary)
        return route.fulfill({
          json: { activity: posted.get(Number(summary[1]))?.activity ?? null },
        });
      if (path === `/api/teacher/submissions/${shared.id}/similarity`)
        return route.fulfill({
          json: {
            status: "analyzed",
            compared: 1,
            matches: [
              {
                submission_id: 99,
                shared_fingerprints: 8,
                containment: 0.5,
                jaccard: 0.25,
              },
            ],
          },
        });
      if (
        path === `/api/teacher/submissions/${shared.id}/code-review` ||
        path === `/api/teacher/submissions/${automatic.id}/code-review`
      )
        return route.fulfill({
          json: {
            status: "analyzed",
            score: 65,
            review_suggested: true,
            findings: [
              {
                label: "Перехват конкретных исключений",
                points: 10,
                lines: [4],
              },
            ],
          },
        });
      return route.fulfill({ json: [] });
    });
    const history = await staff.newPage();
    await history.goto(`/history?id=${shared.id}`);
    const analysis = history.getByRole("region", {
      name: "Статический анализ кода",
    });
    await expect(analysis.getByText("Баллы по правилам — 65")).toBeVisible();
    await expect(analysis.getByText("Строки 4")).toBeVisible();
    await expect(
      history.getByRole("button", { name: "Зачесть" }),
    ).toBeVisible();
    await history.getByText("Сводка правок редактора", { exact: true }).click();
    await expect(history.getByText(/Правок 2, вставок 0/)).toBeVisible();
    await history
      .getByText("Токенное сходство решений", { exact: true })
      .click();
    await expect(
      history.getByRole("button", { name: "Отправка №99" }),
    ).toBeVisible();
    await history.getByRole("button", { name: "Закрыть" }).click();
    await expect(
      history.getByRole("columnheader", { name: "Автор" }),
    ).toBeVisible();
    await history
      .getByRole("button", { name: /Упражнение с автотестами/ })
      .click();
    await expect(analysis.getByText("Баллы по правилам — 65")).toBeVisible();
    await expect(history.getByRole("button", { name: "Зачесть" })).toHaveCount(
      0,
    );
  } finally {
    await staff.close();
  }
  await checkbox.uncheck();
  expect((await submit()).body.editor_activity).toBeUndefined();

  await page.getByRole("button", { name: "Входные данные" }).click();
  const stdin = page.getByRole("textbox", { name: "Стандартный ввод" });
  await stdin.focus();
  await page.keyboard.press("Control+v");
  await expect(stdin).toHaveValue("print(2)");

  exercise.kind = "written";
  exercise.template = "";
  await page.reload();
  const writtenEditor = editor.getByRole("textbox", {
    name: "Письменный ответ",
  });
  await writtenEditor.focus();
  await expect(writtenEditor).toBeFocused();
  await page.keyboard.press("Control+v");
  await expect(editor.locator(".view-lines")).toHaveText("print(2)");

  await page.goto(`/history?id=${shared.id}`);
  await expect(
    page.getByRole("dialog").getByText("print(3)", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Статический анализ кода" }),
  ).toHaveCount(0);
  expect(studentAnalysisRequests).toBe(0);
});
