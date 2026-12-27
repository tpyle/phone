type Child = Node | string | null | undefined | false;
type Props = Record<string, string | number | boolean | ((e: any) => void)>;

/**
 * Creates an element. Functions become event listeners, true and false switch
 * attributes on and off, and other values are set as attributes. Strings are
 * only ever inserted as text, so content from other players cannot add markup.
 */
export function h<K extends keyof HTMLElementTagNameMap>(
  tag: K, props: Props = {}, ...children: Child[]
): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag);
  for (const [name, value] of Object.entries(props)) {
    if (typeof value === "function") {
      el.addEventListener(name, value);
    } else if (value === true) {
      el.setAttribute(name, "");
    } else if (value !== false) {
      el.setAttribute(name, String(value));
    }
  }
  el.append(...children.filter((c): c is Node | string => !!c));
  return el;
}

/** Runs action when the form is submitted, without leaving the page. */
export function onSubmit(action: (form: FormData) => void): (e: SubmitEvent) => void {
  return (e) => {
    e.preventDefault();
    action(new FormData(e.target as HTMLFormElement));
  };
}
