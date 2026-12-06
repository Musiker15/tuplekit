// SPDX-License-Identifier: AGPL-3.0-only
// Shared building blocks. They wrap React Aria Components, which bring
// keyboard and screen reader support, and apply the design tokens.
import type { ReactNode } from "react";
import {
  Button as AriaButton,
  type ButtonProps,
  Dialog,
  FieldError,
  Heading,
  Input,
  Label,
  Modal,
  ModalOverlay,
  Text,
  TextArea,
  TextField,
} from "react-aria-components";

type Variant = "primary" | "secondary" | "danger" | "quiet";

const variants: Record<Variant, string> = {
  primary: "bg-accent text-on-accent hover:bg-accent-hover border border-accent",
  secondary: "bg-raised text-fg border border-control hover:bg-surface",
  danger: "bg-danger text-bg border border-danger hover:opacity-90",
  quiet: "bg-transparent text-accent underline-offset-2 hover:underline border border-transparent",
};

export function Button({
  variant = "secondary",
  className = "",
  ...props
}: ButtonProps & { variant?: Variant; className?: string }) {
  return (
    <AriaButton
      {...props}
      className={`inline-flex min-h-10 items-center justify-center gap-2 rounded-md px-4 py-2 text-sm font-medium disabled:cursor-not-allowed disabled:opacity-60 ${variants[variant]} ${className}`}
    />
  );
}

export function Field({
  label,
  name,
  value,
  onChange,
  type = "text",
  description,
  error,
  required,
  autoComplete,
  multiline,
  inputMode,
  maxLength,
}: {
  label: string;
  name: string;
  value: string;
  onChange: (v: string) => void;
  type?: string;
  description?: string;
  error?: string;
  required?: boolean;
  autoComplete?: string;
  multiline?: boolean;
  inputMode?: "numeric" | "text" | "email";
  maxLength?: number;
}) {
  const control =
    "w-full rounded-md border border-control bg-raised px-3 py-2 text-fg data-[invalid]:border-danger";
  return (
    <TextField
      name={name}
      value={value}
      onChange={onChange}
      type={type}
      isRequired={required}
      isInvalid={Boolean(error)}
      validationBehavior="aria"
      autoComplete={autoComplete}
      inputMode={inputMode}
      maxLength={maxLength}
      className="flex flex-col gap-1"
    >
      <Label className="text-sm font-medium">{label}</Label>
      {multiline ? (
        <TextArea className={`${control} min-h-28 font-mono text-sm`} />
      ) : (
        <Input className={control} />
      )}
      {description && (
        <Text slot="description" className="text-sm text-muted">
          {description}
        </Text>
      )}
      <FieldError className="text-sm text-danger">{error}</FieldError>
    </TextField>
  );
}

export function SelectField({
  label,
  value,
  onChange,
  options,
  description,
  id,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  options: { value: string; label: string }[];
  description?: string;
  id: string;
}) {
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-sm font-medium">
        {label}
      </label>
      <select
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        aria-describedby={description ? `${id}-desc` : undefined}
        className="w-full rounded-md border border-control bg-raised px-3 py-2 text-fg"
      >
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
      {description && (
        <p id={`${id}-desc`} className="text-sm text-muted">
          {description}
        </p>
      )}
    </div>
  );
}

export function Alert({
  children,
  tone = "danger",
}: {
  children: ReactNode;
  tone?: "danger" | "warning";
}) {
  const styles =
    tone === "danger" ? "border-danger bg-danger-soft" : "border-warning bg-warning-soft";
  return (
    <div role="alert" className={`rounded-md border-l-4 px-4 py-3 ${styles}`}>
      {children}
    </div>
  );
}

/** A polite live region; screen readers announce changes of its content. */
export function Status({
  children,
  tone = "success",
}: {
  children?: ReactNode;
  tone?: "success" | "info";
}) {
  const styles =
    tone === "success" ? "border-success bg-success-soft" : "border-accent bg-accent-soft";
  return (
    <output aria-live="polite" className="block">
      {children && <div className={`rounded-md border-l-4 px-4 py-3 ${styles}`}>{children}</div>}
    </output>
  );
}

export function PageHeader({
  title,
  description,
  actions,
}: {
  title: string;
  description?: string;
  actions?: ReactNode;
}) {
  return (
    <div className="mb-6 flex flex-wrap items-start justify-between gap-4">
      <div>
        <h1 className="text-2xl font-semibold">{title}</h1>
        {description && <p className="mt-1 max-w-prose text-muted">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
    </div>
  );
}

export function Section({
  title,
  children,
  description,
}: {
  title: string;
  children: ReactNode;
  description?: string;
}) {
  return (
    <section className="mb-8 rounded-lg border border-line bg-raised p-5">
      <h2 className="text-lg font-semibold">{title}</h2>
      {description && <p className="mt-1 mb-4 max-w-prose text-muted">{description}</p>}
      {!description && <div className="mb-4" />}
      {children}
    </section>
  );
}

export function EmptyState({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="rounded-lg border border-dashed border-control p-8 text-center">
      <p className="font-medium">{title}</p>
      {children && <div className="mt-2 text-muted">{children}</div>}
    </div>
  );
}

export function Badge({
  children,
  tone = "neutral",
}: {
  children: ReactNode;
  tone?: "neutral" | "danger" | "success" | "warning";
}) {
  const styles = {
    neutral: "border-control text-fg",
    danger: "border-danger text-danger bg-danger-soft",
    success: "border-success text-success bg-success-soft",
    warning: "border-warning text-warning bg-warning-soft",
  }[tone];
  return (
    <span className={`inline-block rounded border px-2 py-0.5 text-xs font-semibold ${styles}`}>
      {children}
    </span>
  );
}

export function DialogFrame({
  isOpen,
  onOpenChange,
  title,
  children,
  dismissable = true,
}: {
  isOpen: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  children: ReactNode;
  dismissable?: boolean;
}) {
  return (
    <ModalOverlay
      isOpen={isOpen}
      onOpenChange={onOpenChange}
      isDismissable={dismissable}
      isKeyboardDismissDisabled={!dismissable}
      className="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto bg-black/60 p-4 sm:items-center"
    >
      <Modal className="w-full max-w-lg rounded-lg border border-line bg-raised p-6 shadow-xl">
        <Dialog className="outline-none">
          <Heading slot="title" className="mb-4 text-xl font-semibold">
            {title}
          </Heading>
          {children}
        </Dialog>
      </Modal>
    </ModalOverlay>
  );
}

/** Shows server values as plain text in a monospace font; never as HTML. */
export function Code({ children }: { children: ReactNode }) {
  return <code className="rounded bg-surface px-1 font-mono text-sm break-all">{children}</code>;
}
