import {
  expect,
  test,
  type APIRequestContext,
  type BrowserContext,
  type Page,
} from "@playwright/test";
import { randomBytes } from "node:crypto";
import { readFile } from "node:fs/promises";
import type { Exercise } from "../src/lib/types";
async function enterStudent(page: Page, login: string, password = login) {
  await page.goto("/login");
  await page.getByLabel("Логин", { exact: true }).fill(login);
  await page.getByLabel("Пароль", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Войти", exact: true }).click();
}

async function provisionStudent(
  request: APIRequestContext,
  name: string,
  group: string,
) {
  const admin = await request.post("/api/auth/staff/login", {
    data: {
      login: process.env.E2E_ADMIN_LOGIN || "admin",
      password: process.env.E2E_ADMIN_PASSWORD,
    },
  });
  expect(admin.ok()).toBe(true);
  const response = await request.post("/api/teacher/groups", {
    data: { name: group },
  });
  expect(response.ok()).toBe(true);
  const { id } = await response.json();
  const code = randomBytes(4).toString("hex").toUpperCase();
  const roster = await request.post("/api/teacher/groups/" + id + "/invites", {
    data: { students: [{ full_name: name, code }] },
  });
  expect(roster.ok()).toBe(true);
  return code;
}
async function enterStaff(page: Page) {
  await page.goto("/staff/login");
  await page
    .getByRole("textbox", { name: "Логин", exact: true })
    .fill(process.env.E2E_ADMIN_LOGIN || "admin");
  await page
    .getByLabel("Пароль", { exact: true })
    .fill(process.env.E2E_ADMIN_PASSWORD!);
  await page.getByRole("button", { name: "Войти", exact: true }).click();
  await expect(
    page.getByRole("link", { name: "Администрирование", exact: true }),
  ).toBeVisible();
}

test("shows login field errors before sending credentials", async ({
  page,
}) => {
  const loginRequests: string[] = [];
  page.on("request", (request) => {
    if (request.method() === "POST" && request.url().endsWith("/login"))
      loginRequests.push(request.url());
  });
  const submit = page.getByRole("button", { name: "Войти", exact: true });
  await page.goto("/login");
  await submit.click();
  const login = page.getByLabel("Логин", { exact: true });
  const studentPassword = page.getByLabel("Пароль", { exact: true });
  await expect(login).toBeFocused();
  await expect(login).toHaveAttribute("aria-invalid", "true");
  await expect(studentPassword).toHaveAttribute("aria-invalid", "true");
  await login.fill("invalid login");
  await studentPassword.fill("pass");
  await submit.click();
  await expect(login).toHaveAccessibleDescription(
    "Проверьте, что в логине нет пробелов.",
  );
  await expect(studentPassword).toHaveAttribute("aria-invalid", "false");

  await page.goto("/staff/login");
  await page
    .getByRole("textbox", { name: "Логин", exact: true })
    .fill("ad min");
  const password = page.getByLabel("Пароль", { exact: true });
  await password.fill("Я".repeat(37));
  await submit.click();
  await expect(
    page.getByText("Проверьте, что в логине нет пробелов."),
  ).toBeVisible();
  await expect(password).toHaveAccessibleDescription(
    "Пароль должен занимать до 72 байт.",
  );
  expect(loginRequests).toHaveLength(0);
});

test("student: changes initial password and restores saved work across login", async ({
  page,
}) => {
  const fullName = `Александр Учебный ${Date.now()}`;
  const group = `ТЕСТ-${Date.now() % 1000000}`;
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  test.skip(!process.env.E2E_ADMIN_PASSWORD, "Set E2E_ADMIN_PASSWORD");
  const login = await provisionStudent(page.request, fullName, group);
  await enterStudent(page, login);
  await expect(
    page.getByRole("heading", { name: /Привет, АЛЕКСАНДР/ }),
  ).toBeVisible();
  const me = await (await page.request.get("/api/auth/me")).json();
  const catalog = await (await page.request.get("/api/catalog")).json();
  const exercise = catalog.exercises.find(
    (e: { catalog_key: string }) => e.catalog_key === "practice-3-4:3.4.1",
  );
  const draftURL = "/api/exercises/" + exercise.id + "/draft";
  await page.goto("/exercise?id=" + exercise.id);
  await expect(page.locator(".monaco-editor")).toBeVisible();
  await page.locator(".monaco-editor").click({ position: { x: 180, y: 80 } });
  await page.keyboard.press("Control+a");
  await page.keyboard.insertText(
    'delay = float(input())\nprint("Высокая задержка" if delay > 100 else "Задержка в норме")\n',
  );
  await expect
    .poll(async () => (await (await page.request.get(draftURL)).json()).code)
    .toContain("Высокая задержка");
  await page.reload();
  await expect(
    page.getByText("Черновик сохранён", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Запустить", exact: true }).click();
  if (process.env.E2E_RUNNER_AVAILABLE === "true")
    await expect(
      page.getByText("Пройдено 4 из 4 тестов", { exact: true }),
    ).toBeVisible();
  else
    await expect(page.locator('.console-body [role="alert"]')).toContainText(
      /Сервис исполнения/,
    );
  await page
    .getByRole("link", { name: "История решений", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "История отправок", exact: true }),
  ).toBeVisible();
  await page
    .getByRole("link", { name: "Настройки аккаунта", exact: true })
    .click();
  await page.getByLabel("Текущий пароль", { exact: true }).fill(login);
  await page
    .getByLabel("Новый пароль", { exact: true })
    .fill("changed-password-1");
  await page
    .getByLabel("Подтверждение нового пароля", { exact: true })
    .fill("changed-password-1");
  await page.getByRole("button", { name: "Сохранить пароль" }).click();
  await expect(page.getByText("Пароль изменён.")).toBeVisible();
  await page.getByRole("button", { name: "Выйти", exact: true }).click();
  await expect(page).toHaveURL(/\/login/);
  await enterStudent(page, login, "changed-password-1");
  await expect(
    page.getByRole("heading", { name: /Привет, АЛЕКСАНДР/ }),
  ).toBeVisible();
  const again = await (await page.request.get("/api/auth/me")).json();
  expect(again.id).toBe(me.id);
  expect((await (await page.request.get(draftURL)).json()).code).toContain(
    "Высокая задержка",
  );
  expect(errors).toEqual([]);
});

test.describe("practice editor controls", () => {
  const preview = process.env.E2E_PREVIEW === "true";
  let cookies: Awaited<ReturnType<BrowserContext["cookies"]>> = [];

  test.beforeAll(async ({ playwright }) => {
    if (preview) return;
    test.skip(!process.env.E2E_ADMIN_PASSWORD, "Set E2E_ADMIN_PASSWORD");
    const request = await playwright.request.newContext({
      baseURL: process.env.E2E_URL || "http://localhost:3000",
    });
    try {
      const suffix = randomBytes(4).toString("hex");
      const code = await provisionStudent(
        request,
        "Студент Практики " + suffix,
        "ПРАКТИКА-" + suffix,
      );
      const login = await request.post("/api/auth/login", {
        data: { login: code, password: code },
      });
      expect(login.ok()).toBe(true);
      cookies = (await request.storageState()).cookies;
    } finally {
      await request.dispose();
    }
  });

  async function openPractice(page: Page, title: RegExp) {
    await page.context().addCookies(cookies);
    await page.goto("/");
    await page.getByRole("link", { name: "Лабораторные", exact: true }).click();
    await page
      .locator(".exercise-table")
      .getByRole("link", { name: title })
      .click();
    await expect(page.getByRole("heading", { name: title })).toBeVisible();
  }

  test("loads examples and separates execution from teacher review", async ({
    page,
  }) => {
    await openPractice(page, /Преобразование введённых данных/);
    await expect(
      page.getByRole("heading", { name: "Пример ввода и вывода" }),
    ).toBeVisible();
    await expect(page.locator(".example")).toContainText(
      "100.5 <class 'float'>",
    );
    await page.getByRole("button", { name: "Входные данные" }).click();
    const stdin = page.getByRole("textbox", { name: "Стандартный ввод" });
    await expect(stdin).toHaveValue("100.5\n12\n65.0\n");
    const example = page.getByRole("button", {
      name: "Подставить пример",
      exact: true,
    });
    await expect(example).toHaveCount(1);
    await stdin.fill("200\n10\n30");
    await example.click();
    await expect(stdin).toHaveValue("100.5\n12\n65.0\n");
    await stdin.fill("200\n10\n30");
    for (const [name, endpoint, body] of [
      ["Запустить с этими данными", "/run", { stdin: "200\n10\n30" }],
      ["Отправить на проверку", "/submit", { code: expect.any(String) }],
    ] as const) {
      const button = page.getByRole("button", { name, exact: true });
      if (preview) {
        await expect(button).toBeDisabled();
      } else {
        const response = page.waitForResponse(
          (r) => r.url().endsWith(endpoint) && r.request().method() === "POST",
        );
        await button.click();
        const submitted = await response;
        expect(submitted.status()).toBe(202);
        expect(submitted.request().postDataJSON()).toMatchObject(body);
      }
    }
    if (!preview)
      await expect(page.getByLabel("Статус проверки")).toContainText(
        "На проверке преподавателя",
      );
  });

  test("validates blank solutions and UTF-8 input before requesting a run", async ({
    page,
  }) => {
    test.skip(preview, "Execution requires the API");
    await openPractice(page, /Преобразование введённых данных/);
    const submissions: string[] = [];
    page.on("request", (request) => {
      if (request.method() === "POST" && request.url().endsWith("/run"))
        submissions.push(request.url());
    });

    await page.locator(".monaco-editor").click({ position: { x: 180, y: 80 } });
    await page.keyboard.press("Control+a");
    await page.keyboard.insertText(" \u00a0");
    await page.keyboard.press("Control+Enter");
    const codeError = page.getByText("Введите код.", { exact: true });
    await expect(codeError).toBeVisible();
    await page.keyboard.press("Control+a");
    await page.keyboard.insertText("print(1)");
    await expect(codeError).toBeHidden();

    await page.getByRole("button", { name: "Входные данные" }).click();
    const stdin = page.getByRole("textbox", { name: "Стандартный ввод" });
    await stdin.fill("я".repeat(16384));
    await expect(stdin).toHaveAttribute("aria-invalid", "false");
    await stdin.fill("я".repeat(16385));
    const inputError = page.getByText("Входные данные превышают 32 КБ.", {
      exact: true,
    });
    await expect(inputError).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Запустить с этими данными" }),
    ).toBeDisabled();
    expect(submissions).toHaveLength(0);
    await stdin.fill("100.5\n12\n65.0\n");
    await expect(inputError).toBeHidden();
  });

  test("opens and closes example files", async ({ page }) => {
    await openPractice(page, /Файл отчёта об ошибках/);
    const example = page.locator(".example");
    await expect(example).toContainText("Нет вывода в консоль");
    const input = example.getByText("Исходный файл logs.log", { exact: true });
    const output = example.getByText("Файл результата report.txt", {
      exact: true,
    });
    await input.click();
    await expect(example.getByText(/Router-01 INFO Link up/)).toBeVisible();
    await output.click();
    await expect(
      example.getByText(/ОШИБКИ СЕТЕВОГО ОБОРУДОВАНИЯ/),
    ).toBeVisible();
    await output.click();
    await expect(
      example.getByText(/ОШИБКИ СЕТЕВОГО ОБОРУДОВАНИЯ/),
    ).toBeHidden();
  });

  test("restores the latest draft when reopening an exercise during a save", async ({
    page,
  }) => {
    test.skip(preview, "Drafts require the API");
    await openPractice(page, /Проверка наличия файла/);
    const editor = page.locator(".monaco-editor");
    await editor.click({ position: { x: 180, y: 80 } });
    await page.keyboard.press("Control+a");
    const code = "print('latest draft')";
    await page.keyboard.insertText(code);
    let resumeSave!: () => void;
    const paused = new Promise<void>((resolve) => {
      resumeSave = resolve;
    });
    await page.route("**/draft", async (route) => {
      if (route.request().method() === "PUT") await paused;
      await route.continue();
    });
    try {
      await page.getByRole("link", { name: "К лабораторным" }).click();
      await page.getByRole("link", { name: /Проверка наличия файла/ }).click();
    } finally {
      resumeSave();
    }
    await expect(editor.locator(".view-lines")).toContainText(code);
  });

  test("keeps an undo made while the previous draft is saving", async ({
    page,
  }) => {
    test.skip(preview, "Drafts require the API");
    await openPractice(page, /Обработка отсутствующего файла/);
    const editor = page.locator(".monaco-editor");
    async function replaceCode(value: string) {
      await editor.click({ position: { x: 180, y: 80 } });
      await page.keyboard.press("Control+a");
      await page.keyboard.insertText(value);
    }
    const draftURL =
      "/api/exercises/" + new URL(page.url()).searchParams.get("id") + "/draft";
    const original = "print(1)";
    const intermediate = "print(2)";
    await replaceCode(original);
    const savedCode = async () =>
      (await (await page.request.get(draftURL)).json()).code;
    await expect.poll(savedCode).toBe(original);
    let release!: () => void;
    const paused = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route("**/draft", async (route) => {
      if (
        route.request().method() === "PUT" &&
        route.request().postDataJSON().code === intermediate
      )
        await paused;
      await route.continue();
    });
    const previousSave = page.waitForRequest(
      (r) => r.method() === "PUT" && r.url().endsWith(draftURL),
    );
    const restored = page.waitForResponse(
      (r) =>
        r.request().method() === "PUT" &&
        r.url().endsWith(draftURL) &&
        r.request().postDataJSON().code === original,
    );
    try {
      await replaceCode(intermediate);
      await previousSave;
      await replaceCode(original);
    } finally {
      release();
    }
    expect((await restored).ok()).toBe(true);
    expect(await savedCode()).toBe(original);
  });

  test("keeps manual-work actions and logout accessible on mobile", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openPractice(page, /Запись и чтение сведений об устройстве/);
    await expect(page.getByText("Один из возможных вариантов.")).toBeVisible();
    const submit = page.getByRole("button", { name: "Отправить на проверку" });
    if (preview) {
      await expect(submit).toBeDisabled();
    } else {
      await submit.click();
      await expect(page.getByLabel("Статус проверки")).toContainText(
        "На проверке преподавателя",
      );
    }
    await page.getByRole("button", { name: "Выйти", exact: true }).click();
    await expect(page).toHaveURL(/\/login\/?$/);
  });
});

test("teacher: semester date, group roster, namesakes, multiple devices and session clearing", async ({
  page,
  browser,
}) => {
  test.skip(!process.env.E2E_ADMIN_PASSWORD, "Set E2E_ADMIN_PASSWORD");
  await enterStaff(page);
  await page.getByRole("link", { name: "Группы и вход", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Группы и вход", exact: true }),
  ).toBeVisible();
  const group = `E${Date.now()}`;
  const name = "Иванов Иван Иванович";
  const firstCode = randomBytes(4).toString("hex").toUpperCase();
  const secondCode = randomBytes(4).toString("hex").toUpperCase();
  const target = new Date(Date.now() + 45 * 86400000)
    .toISOString()
    .slice(0, 10);
  await page
    .getByLabel("Дата окончания семестра", { exact: true })
    .fill(target);
  await page
    .getByRole("button", { name: "Сохранить настройки", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText("Настройки сохранены");
  await page
    .getByRole("button", { name: "Добавить группу", exact: true })
    .click();
  let dialog = page.getByRole("dialog", { name: "Настройка группы" });
  await dialog
    .getByRole("textbox", { name: "Название группы", exact: true })
    .fill(group);
  await dialog
    .getByRole("button", { name: "Сохранить группу", exact: true })
    .click();
  await expect(dialog).toHaveCount(0);
  const card = page
    .locator(".identity-card")
    .filter({ has: page.getByRole("heading", { name: group, exact: true }) });
  await card
    .getByRole("button", { name: "Список и логины", exact: true })
    .click();
  dialog = page.getByRole("dialog", { name: "Список приглашений" });
  await dialog
    .getByRole("textbox", { name: "ФИО и коды", exact: true })
    .fill(`${name};${firstCode}\n${name};${secondCode}`);
  await dialog
    .getByRole("button", { name: "Загрузить список", exact: true })
    .click();
  await expect(
    dialog.getByText(firstCode, { exact: true }).first(),
  ).toBeVisible();
  await dialog.getByRole("button", { name: "Закрыть", exact: true }).click();
  const options = { baseURL: process.env.E2E_URL || "http://localhost:3000" };
  const one = await browser.newContext(options);
  const two = await browser.newContext(options);
  try {
    const first = await one.newPage();
    const second = await two.newPage();
    await enterStudent(first, firstCode, "wrong-password");
    await expect(first.locator('.form-error[role="alert"]')).toContainText(
      "Не удалось войти",
    );
    await enterStudent(first, firstCode);
    await expect(
      first.getByRole("heading", { name: /Привет, ИВАНОВ/ }),
    ).toBeVisible();
    const identityOne = await (await one.request.get("/api/auth/me")).json();
    const visitCount = async () => {
      const { events } = await (
        await page.request.get(
          "/api/teacher/login-events?student_id=" + identityOne.id,
        )
      ).json();
      return events.filter(
        (event: { event_type: string }) => event.event_type === "visit",
      ).length;
    };
    await first.bringToFront();
    await expect.poll(visitCount).toBe(1);
    await first.reload();
    await expect.poll(visitCount).toBe(2);
    expect(
      (await (await one.request.get("/api/auth/me")).json()).last_login_at,
    ).toBe(identityOne.last_login_at);
    await first
      .getByRole("link", { name: "Лабораторные", exact: true })
      .click();
    expect(await visitCount()).toBe(2);
    expect(
      (
        await one.request.put("/api/exercises/1/draft", {
          data: { code: 'print("saved on device one")' },
        })
      ).status(),
    ).toBe(200);
    await enterStudent(second, secondCode);
    await expect(
      second.getByRole("heading", { name: /Привет, ИВАНОВ/ }),
    ).toBeVisible();
    const identityTwo = await (await two.request.get("/api/auth/me")).json();
    expect(identityTwo.id).not.toBe(identityOne.id);
    expect(
      (await (await two.request.get("/api/exercises/1/draft")).json()).exists,
    ).toBe(false);
    const cookieBefore = (await one.cookies()).find(
      (c) => c.name === "nexcode_session",
    )!;
    const extended = new Date(Date.now() + 60 * 86400000)
      .toISOString()
      .slice(0, 10);
    await page
      .getByLabel("Дата окончания семестра", { exact: true })
      .fill(extended);
    await page
      .getByRole("button", { name: "Сохранить настройки", exact: true })
      .click();
    await expect(page.getByRole("status")).toContainText("Настройки сохранены");
    await expect
      .poll(
        async () =>
          (await (await page.request.get("/api/teacher/identity")).json())
            .semester_end,
      )
      .toBe(extended);
    expect((await one.request.get("/api/auth/me")).status()).toBe(200);
    const cookieAfter = (await one.cookies()).find(
      (c) => c.name === "nexcode_session",
    )!;
    expect(cookieAfter.expires).toBeGreaterThan(cookieBefore.expires);
    await first.getByRole("button", { name: "Выйти", exact: true }).click();
    expect((await two.request.get("/api/auth/me")).status()).toBe(200);
    await enterStudent(first, firstCode);
    await expect(
      first.getByRole("heading", { name: /Привет, ИВАНОВ/ }),
    ).toBeVisible();
    expect((await (await one.request.get("/api/auth/me")).json()).id).toBe(
      identityOne.id,
    );
    expect(
      (await (await one.request.get("/api/exercises/1/draft")).json()).code,
    ).toContain("saved on device one");
    await page
      .getByRole("button", { name: "Журнал действий", exact: true })
      .click();
    await page
      .getByRole("combobox", { name: "Группа в журнале", exact: true })
      .selectOption(group);
    await expect(page.getByText("Отказ", { exact: true })).toBeVisible();
    await expect(
      page.getByText("Посещение", { exact: true }).first(),
    ).toBeVisible();
    await expect(
      page.getByText("Успех", { exact: true }).first(),
    ).toBeVisible();
    await page
      .getByRole("button", { name: "Настройки и группы", exact: true })
      .click();
    await card
      .getByRole("button", { name: `Завершить сессии ${group}`, exact: true })
      .click();
    await page
      .getByRole("dialog", { name: "Завершение сессий" })
      .getByRole("button", { name: "Завершить сессии", exact: true })
      .click();
    await expect(
      page.getByRole("dialog", { name: "Завершение сессий" }),
    ).toHaveCount(0);
    expect((await one.request.get("/api/auth/me")).status()).toBe(401);
    expect((await two.request.get("/api/auth/me")).status()).toBe(401);
    await enterStudent(first, firstCode);
    await expect(
      first.getByRole("heading", { name: /Привет, ИВАНОВ/ }),
    ).toBeVisible();
    expect(
      (await (await one.request.get("/api/exercises/1/draft")).json()).code,
    ).toContain("saved on device one");
  } finally {
    await one.close();
    await two.close();
  }
});
test("student and teacher review an image with separate exercise clocks", async ({
  page,
  browser,
  baseURL,
}) => {
  test.skip(
    !process.env.E2E_ADMIN_PASSWORD || process.env.E2E_PREVIEW === "true",
    "Requires the platform API",
  );
  const suffix = randomBytes(4).toString("hex");
  const group = "СХЕМЫ-" + suffix.toUpperCase();
  const login = await provisionStudent(
    page.request,
    "Иванов Тест " + suffix,
    group,
  );
  await enterStudent(page, login);
  await expect(
    page.getByRole("link", { name: "Настройки аккаунта" }),
  ).toBeVisible();
  const catalog = await (await page.request.get("/api/catalog")).json();
  const exercise = catalog.exercises.find((e: Exercise) => e.kind === "image");
  const taskURL = "/exercise?id=" + exercise.id;
  await page.goto(taskURL);
  await expect(page.getByText("Время работы", { exact: true })).toBeVisible();
  const input = page.locator('input[type="file"]');
  const png = await page.evaluate(() => {
    const canvas = document.createElement("canvas");
    canvas.width = 100;
    canvas.height = 80;
    const context = canvas.getContext("2d")!;
    context.fillStyle = "#2548a4";
    context.fillRect(0, 0, 100, 80);
    return canvas.toDataURL("image/png").split(",")[1];
  });
  const data = {
    name: "схема.png",
    mimeType: "image/png",
    buffer: Buffer.from(png, "base64"),
  };
  const preview = page.getByAltText("Предпросмотр загруженного изображения");
  await input.setInputFiles(data);
  await expect(preview).toBeVisible();
  await page.getByRole("button", { name: "Удалить изображение" }).click();
  await expect(preview).toHaveCount(0);
  const submit = page.getByRole("button", { name: "Отправить на проверку" });
  await expect(submit).toBeDisabled();
  await input.setInputFiles({ ...data, name: "обновлённая-схема.png" });
  await expect(preview).toBeVisible();
  const sent = page.waitForResponse(
    (r) => r.url().endsWith("/submit") && r.request().method() === "POST",
  );
  await submit.click();
  const first = await sent;
  expect(first.status()).toBe(202);
  const { id } = await first.json();
  await expect(page.getByLabel("Статус проверки")).toContainText(
    "На проверке преподавателя",
  );
  await expect
    .poll(() => page.locator(".lab-clock time").innerText())
    .not.toBe("00:00:00");
  await page.getByRole("link", { name: "К лабораторным" }).click();
  const nextExercise = catalog.exercises.find(
    (e: Exercise) => e.lab_id === exercise.lab_id && e.id !== exercise.id,
  );
  const nextClock = page.waitForResponse(
    (response) =>
      response.ok() &&
      response.url().endsWith("/labs/" + exercise.lab_id + "/clock") &&
      response.request().postDataJSON().exercise_id === nextExercise.id,
  );
  await page.goto("/exercise?id=" + nextExercise.id);
  expect((await (await nextClock).json()).elapsed_ms).toBe(0);
  await page.getByRole("link", { name: "К лабораторным" }).click();

  const staff = await browser.newContext({ baseURL });
  try {
    const teacher = await staff.newPage();
    await enterStaff(teacher);
    await teacher.goto("/history?id=" + id);
    await teacher
      .getByRole("button", { name: "Открыть изображение решения" })
      .click();
    const image = teacher.getByRole("dialog", { name: "Изображение решения" });
    await expect(image).toBeVisible();
    await image.getByRole("button", { name: "Увеличить" }).click();
    await expect(image.getByAltText("Изображение решения")).toHaveClass(
      "zoomed",
    );
    await image.getByRole("button", { name: "Закрыть изображение" }).click();
    await teacher
      .getByLabel("Комментарий преподавателя")
      .fill("Добавьте подписи.");
    await teacher.getByRole("button", { name: "На доработку" }).click();
    await expect(teacher.getByText("Максимальная оценка 4 из 5")).toBeVisible();
    await page.bringToFront();
    await page.goto(taskURL);
    await expect(page.getByLabel("Статус проверки")).toContainText(
      "Добавьте подписи.",
    );
    await expect(page.getByLabel("Статус проверки")).toContainText(
      "Максимум 4 из 5",
    );
    await expect
      .poll(() => page.locator(".lab-clock time").innerText())
      .not.toBe("00:00:00");
    await input.setInputFiles(data);
    await expect(preview).toBeVisible();
    const resent = page.waitForResponse(
      (r) => r.url().endsWith("/submit") && r.request().method() === "POST",
    );
    await submit.click();
    const second = await resent;
    expect(second.status()).toBe(202);
    await teacher.goto("/history?id=" + (await second.json()).id);
    const snapshot = teacher.getByText(/Время на момент отправки ·/);
    await expect(snapshot).toBeVisible();
    const submittedTime = (await snapshot.innerText()).split(" · ")[1];
    await teacher.getByRole("button", { name: "Зачесть" }).click();
    await expect(teacher.getByText("Оценка 4 из 5")).toBeVisible();
    await teacher.getByRole("button", { name: "Закрыть", exact: true }).click();
    await teacher.getByRole("link", { name: "Студенты", exact: true }).click();
    await teacher.getByLabel("Фильтр по учебным группам").selectOption(group);
    await expect(teacher.locator(".student-card")).toHaveCount(1);
    await expect(teacher.locator(".student-card")).toContainText(
      "Последний вход",
    );
    await teacher.getByRole("button", { name: "Прогресс и время" }).click();
    await expect(teacher.getByText("Время по лабораторным")).toBeVisible();
    await expect(teacher.getByText(/Начато ·/).first()).toBeVisible();
    const taskProgress = teacher
      .locator(".student-exercises > div")
      .filter({ hasText: exercise.title });
    await expect(
      taskProgress.getByText(/Текущее время/).locator(".mono"),
    ).not.toHaveText("00:00:00");
    await expect(
      taskProgress.getByText(/При сдаче/).locator(".mono"),
    ).toHaveText(submittedTime);
    await teacher.getByRole("link", { name: "Журнал действий" }).click();
    await expect(
      teacher.getByText("Отправлено на проверку", { exact: true }),
    ).toHaveCount(2);
    await expect(teacher.getByText("Открыто задание").first()).toBeVisible();
    await teacher.locator(".journal-exercise a").first().click();
    await expect(teacher.getByText(/Время на момент отправки ·/)).toContainText(
      submittedTime,
    );
    await page.reload();
    await expect(page.getByLabel("Статус проверки")).toContainText(
      "Оценка 4 из 5",
    );
    const online = async () => {
      const response = await teacher.request.get("/api/teacher/students", {
        params: { group },
      });
      return (await response.json())[0].online;
    };
    await page.bringToFront();
    await expect.poll(online).toBe(true);
    await page.close();
    await expect.poll(online).toBe(false);
  } finally {
    await staff.close();
  }
});

test("staff catalog and administration still work", async ({ page }) => {
  test.skip(!process.env.E2E_ADMIN_PASSWORD, "Set E2E_ADMIN_PASSWORD");
  await enterStaff(page);
  await page
    .getByRole("link", { name: "Каталог заданий", exact: true })
    .click();
  const title = `Импорт ${Date.now()}`;
  const downloadEvent = page.waitForEvent("download");
  await page.getByRole("button", { name: "Скачать каталог" }).click();
  const download = await downloadEvent;
  const exported = await readFile((await download.path())!, "utf8");
  const labs: { exercises: Exercise[] }[] = JSON.parse(exported).labs;
  const kinds = labs.flatMap((lab) =>
    lab.exercises.map((exercise) => exercise.kind),
  );
  expect(new Set(kinds)).toEqual(
    new Set(["python", "python_review", "written", "image"]),
  );
  const privateGroup = await page.request.post("/api/teacher/groups", {
    data: { name: "ИМПОРТ-" + Date.now().toString().slice(-10) },
  });
  expect(privateGroup.status()).toBe(200);
  const { id: group_id } = await privateGroup.json();
  const imported = await page.request.post("/api/teacher/import", {
    data: { labs: labs.map((lab) => ({ ...lab, group_id })) },
  });
  expect(imported.status()).toBe(201);
  expect(await imported.json()).toEqual({
    labs: labs.length,
    exercises: kinds.length,
  });
  await page.getByLabel("Импорт каталога").setInputFiles({
    name: "catalog.json",
    mimeType: "application/json",
    buffer: Buffer.from(
      JSON.stringify({
        labs: [
          {
            title,
            description: "Тест",
            position: 8,
            exercises: [
              {
                title: "Тест суммы",
                statement: "Выведите сумму.",
                template: "# code",
                tests:
                  '{"stdin":"2\\n3\\n","stdout":"5\\n"}\n  \n{"stdin":"1\\n1\\n","stdout":"2\\n"}',
                timeout_ms: 5000,
                memory_mb: 128,
              },
            ],
          },
        ],
      }),
    ),
  });
  await expect(
    page.getByRole("heading", { name: title, exact: true }),
  ).toBeVisible();
  await expect(
    page
      .locator(".manage-lab")
      .filter({ has: page.getByRole("heading", { name: title, exact: true }) })
      .locator(".manage-exercise small"),
  ).toContainText("2 теста");
  await page.getByRole("link", { name: "Студенты", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Прогресс студентов", exact: true }),
  ).toBeVisible();
  const csv = await page.request.get("/api/teacher/export");
  expect(csv.status()).toBe(200);
  expect(await csv.text()).toContain("student_id,full_name,group_name");
  await page
    .getByRole("link", { name: "Администрирование", exact: true })
    .click();
  await expect(
    page.getByRole("combobox", { name: "Роль admin", exact: true }),
  ).toBeDisabled();
  await page.setViewportSize({ width: 1024, height: 900 });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
});
