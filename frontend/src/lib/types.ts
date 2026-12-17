export type User = {
  id: number;
  login: string;
  name: string;
  role: "student" | "teacher" | "admin";
  blocked: boolean;
  created_at: string;
  full_name: string;
  group_name: string;
  invite_code_id: number | null;
  last_login_at: string;
  last_login_ip: string;
  initial_password?: boolean;
};
export type StudentGroup = {
  id: number;
  name: string;
  invite_required: boolean;
  members?: number;
  codes?: number;
};
export type LoginOptions = {
  groups: StudentGroup[];
  semester_end: string;
};
export type LoginEvent = {
  id: number;
  user_id: number | null;
  full_name: string;
  group_name: string;
  ip: string;
  success: boolean;
  created_at: string;
  event_type:
    | "login"
    | "visit"
    | "exercise_open"
    | "submit"
    | "logout"
    | "switch";
  exercise_title?: string;
  submission_id?: number;
};
export type Lab = {
  id: number;
  title: string;
  description: string;
  position: number;
  source: string;
  document_url?: string;
  group_id?: number | null;
};
export type Exercise = {
  id: number;
  lab_id: number;
  title: string;
  statement: string;
  template: string;
  tests?: string;
  timeout_ms: number;
  memory_mb: number;
  difficulty: string;
  position: number;
  status: string;
  test_count: number;
  kind: "python" | "python_review" | "written" | "image";
  catalog_key?: string;
};
export type Catalog = { labs: Lab[]; exercises: Exercise[] };
export type ExerciseExample = {
  stdin: string;
  stdout: string;
  files?: Record<string, string>;
  expected_files?: Record<string, string>;
};
export type Diagnostic = {
  code: string;
  message: string;
  location: { row: number; column: number };
};
export type TestResult = {
  stdin: string;
  stdout: string;
  stderr: string;
  exit_code: number;
  duration_ms: number;
  timed_out: boolean;
  output_limit: boolean;
  passed: boolean;
};
// Expected stdout and actual stdout are named explicitly in the report wire format.
export type Result = {
  stdin: string;
  expected: string;
  actual: string;
  stderr: string;
  exit_code: number;
  duration_ms: number;
  timed_out: boolean;
  output_limit: boolean;
  passed: boolean;
  files?: Record<string, string>;
  input_files?: Record<string, string>;
  expected_files?: Record<string, string>;
};
export type Report = {
  exercise_elapsed_ms?: number | null;
  review?: "pending" | "accepted" | "revision" | "superseded";
  feedback?: string;
  grade?: number;
  max_grade?: number;
  run_mode?: "run" | "check";
  results?: Result[];
  lint?: Diagnostic[];
  passed?: number;
  total?: number;
  error?: string;
};
export type EditorActivity = {
  version: 1;
  edits: number;
  pastes: number;
  undos: number;
  redos: number;
  added_units: number;
  removed_units: number;
  active_seconds: number;
};
export type CodeSimilarity = {
  status: "pending" | "analyzed" | "insufficient_data" | "error" | "disabled";
  compared: number;
  matches: {
    submission_id: number;
    shared_fingerprints: number;
    containment: number;
    jaccard: number;
  }[];
};
export type Submission = {
  id: number;
  user_id: number;
  exercise_id: number;
  code: string;
  mode: string;
  status: string;
  report: Report;
  has_image?: boolean;
  created_at: string;
  title: string;
  login?: string;
};
export type SubmissionSummary = {
  id: number;
  user_id: number;
  exercise_id: number;
  mode: string;
  status: string;
  review?: "pending" | "accepted" | "revision" | "superseded";
  created_at: string;
  title: string;
  login?: string;
};
export type SubmissionPage = {
  submissions: SubmissionSummary[];
  next_before: number;
};
export type Student = {
  user: User;
  solved: number;
  total: number;
  online: boolean;
  lab_times: {
    lab_id: number;
    title: string;
    elapsed_ms: number;
    started_at: string;
  }[];
  progress: {
    exercise_id: number;
    title: string;
    status: string;
    elapsed_ms: number;
    submitted_elapsed_ms: number | null;
  }[];
};

export type ExerciseReview = {
  id?: number;
  status: "not_submitted" | "review" | "revision" | "passed";
  returns: number;
  max_grade: number;
  grade?: number;
  feedback?: string;
  return_reason?: string;
  has_image?: boolean;
};
