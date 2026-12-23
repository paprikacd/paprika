import { Plus, Trash2 } from "lucide-react";
import type { ParameterDraft } from "./explorer-draft";
import { GammaButton } from "./gamma/button";
import { GammaInput } from "./gamma/input";
import { GammaSelect } from "./gamma/select";
import { GammaSwitch } from "./gamma/switch";
import { FormField } from "./page/controls";
import "./lazy-style-boundary.css?explorer";
import styles from "./explorer.module.css";

/** The blanks in the question, filled in for this run only. */
export function TestValues({ parameters, values, onChange }: {
  parameters: readonly ParameterDraft[];
  values: Readonly<Record<string, string>>;
  onChange: (name: string, value: string | undefined) => void;
}) {
  if (!parameters.length) return null;
  return (
    <div className={styles.blanks}>
      <p className={styles.quiet}>With these filled in, for this run only:</p>
      {parameters.map((parameter, index) => {
        const filled = Object.hasOwn(values, parameter.name);
        return (
          <div className={styles.blank} key={index}>
            <span aria-hidden="true">{parameter.label || parameter.name || `Parameter ${index + 1}`}</span>
            <GammaInput
              aria-label={`Test value for ${parameter.name || `parameter ${index + 1}`}`}
              size="sm"
              value={filled ? values[parameter.name] : ""}
              placeholder={parameter.hasDefault ? `Default: ${parameter.defaultText || '""'}` : "Required value"}
              inputMode={parameter.type === "number" ? "decimal" : undefined}
              maxLength={1024}
              onChange={(event) => onChange(parameter.name, event.target.value)}
            />
            {filled ? (
              <GammaButton variant="quiet" size="sm" aria-label="Reset test value" onClick={() => onChange(parameter.name, undefined)}>Reset</GammaButton>
            ) : null}
          </div>
        );
      })}
    </div>
  );
}

/** The blanks as they are saved: name, kind of value, and what fills them when nothing else does. */
export function ParameterEditor({ parameters, disabled, onAdd, onRemove, onChange }: {
  parameters: readonly ParameterDraft[];
  disabled: boolean;
  onAdd: () => void;
  onRemove: (index: number) => void;
  onChange: (index: number, patch: Partial<ParameterDraft>) => void;
}) {
  return (
    <section className={styles.parameters} aria-label="Query parameters">
      <div className={styles.parametersHead}>
        <p className={styles.quiet}>Write <code>{"{{name}}"}</code> in the question where a dashboard filter should go, then describe it here.</p>
        <GammaButton size="sm" disabled={parameters.length >= 20} onClick={onAdd}>
          <Plus size={14} aria-hidden="true" /> Add parameter
        </GammaButton>
      </div>
      {parameters.map((parameter, index) => (
        <div className={styles.parameter} key={index}>
          <FormField label="Name">
            <GammaInput aria-label={`Parameter ${index + 1} name`} value={parameter.name} maxLength={64} onChange={(event) => onChange(index, { name: event.target.value })} />
          </FormField>
          <FormField label="Label, if any">
            <GammaInput aria-label={`Parameter ${index + 1} label`} value={parameter.label} maxLength={80} onChange={(event) => onChange(index, { label: event.target.value })} />
          </FormField>
          <FormField label="Kind of value">
            <GammaSelect
              aria-label={`Parameter ${index + 1} type`}
              value={parameter.type}
              disabled={disabled}
              options={[
                { value: "string", label: "Text" },
                { value: "list", label: "Text list" },
                { value: "number", label: "Number" },
              ]}
              onValueChange={(type) => onChange(index, { type: type as ParameterDraft["type"] })}
            />
          </FormField>
          <GammaButton iconOnly size="sm" variant="quiet" aria-label={`Remove parameter ${index + 1}`} onClick={() => onRemove(index)}>
            <Trash2 size={14} aria-hidden="true" />
          </GammaButton>
          <div className={styles.parameterDefault}>
            <GammaSwitch
              label={`Default for parameter ${index + 1}`}
              description="Without one, a value is needed each time."
              checked={parameter.hasDefault}
              onChange={(hasDefault) => onChange(index, { hasDefault })}
            />
            {parameter.hasDefault ? (
              <GammaInput
                aria-label={`Parameter ${index + 1} default`}
                placeholder="Saved default"
                value={parameter.defaultText}
                inputMode={parameter.type === "number" ? "decimal" : undefined}
                maxLength={1024}
                onChange={(event) => onChange(index, { defaultText: event.target.value })}
              />
            ) : null}
          </div>
        </div>
      ))}
    </section>
  );
}
