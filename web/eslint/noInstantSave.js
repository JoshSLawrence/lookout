// Saving settings (docs/design/direction.md): a setting on a page changes
// nothing until its form's one Save, so no control saves as it's changed.
// This rule fails on a change handler that sends a request or saves its
// form: an on…Change or onInput prop, such as a Switch's onCheckedChange, a
// Select's onChange or a picker's onUriChange, of any JSX element. A
// Dialog's onOpenChange isn't a change of a setting, so it isn't checked.
//
// A handler sends a request if it, or a function of the same file that it
// calls or is, does any of these:
// - calls or passes on a mutation's mutate or mutateAsync, also once
//   destructured (const { mutate: send } = useMutation(…));
// - calls or passes on a settings form's save, saveOnly or
//   saveOnlyAfterSave, also once destructured, or submits a form
//   (requestSubmit); reading from one, as in editing.save.reset(), isn't
//   saving;
// - calls fetch;
// - calls something from src/api/ that returns a promise, such as
//   api.PUT(…) or setDefaultOrganization(…). With no type information it
//   counts every call into src/api/.
//
// It reads the code as written, so it doesn't catch everything:
// - a function from another file that sends a request itself, or a handler
//   that's a property of an object;
// - a change through a prop of another name, such as onToggle or onRole, or
//   a Switch's onClick;
// - a save on leaving a field (onBlur), in a useEffect, after a delay
//   (setTimeout), or through window.fetch.
// And it can flag a handler that doesn't save as it's changed: one that
// only hands on a callback that saves later, such as a dialog's, or a
// typeahead that searches through src/api/ as it's typed.
// noInstantSave.test.ts checks what it catches.

/** A change handler's prop: on…Change or onInput, but not onOpenChange. */
const changeHandler = /^on(?:[A-Z][A-Za-z]*)?(?:Change|Input)$/;
const notASettingChange = new Set(["onOpenChange"]);

/** Members that send a request or save a form, called or passed on. */
const savingMembers = new Set([
  "mutate",
  "mutateAsync",
  "save",
  "saveOnly",
  "saveOnlyAfterSave",
  "requestSubmit",
]);

function isFunction(node) {
  return node?.type === "ArrowFunctionExpression" || node?.type === "FunctionExpression";
}

/** The API modules: src/api/client and src/api/queries, by any relative path. */
const apiModule = /(?:^|\/)api\/(?:client|queries)(?:\.tsx?)?$/;

/** @type {import("eslint").Rule.RuleModule} */
export const noInstantSave = {
  meta: {
    type: "problem",
    docs: {
      description:
        "Disallow a control whose change handler sends a request: a setting saves with its form's one Save",
    },
    schema: [],
    messages: {
      instantSave:
        "{{prop}} {{what}}, so this control saves as it's changed. A setting on a page saves with its form's one Save: put it in a SettingsForm and set it with form.set (docs/design/direction.md, Saving settings). An action belongs on a Button.",
    },
  },
  create(context) {
    const sourceCode = context.sourceCode;
    const services = sourceCode.parserServices;
    const typed = Boolean(services?.program && services.esTreeNodeToTSNodeMap);
    const checker = typed ? services.program.getTypeChecker() : undefined;

    /** The variable an identifier refers to, from where it's used. */
    function variableOf(identifier) {
      let scope = sourceCode.getScope(identifier);
      while (scope) {
        const found = scope.set.get(identifier.name);
        if (found) return found;
        scope = scope.upper;
      }
      return undefined;
    }

    /** The import declaration an identifier comes from, if it's imported. */
    function importOf(identifier) {
      const def = variableOf(identifier)?.defs[0];
      return def?.type === "ImportBinding" ? def.parent : undefined;
    }

    /**
     * The function a local identifier names: a function declaration, or a
     * variable set to a function or to useCallback(function, …).
     */
    function functionOf(identifier) {
      const def = variableOf(identifier)?.defs[0];
      if (!def) return undefined;
      if (def.type === "FunctionName") return def.node;
      if (def.type !== "Variable" || !def.node.init) return undefined;
      const init = def.node.init;
      if (isFunction(init)) return init;
      if (
        init.type === "CallExpression" &&
        init.callee.type === "Identifier" &&
        init.callee.name === "useCallback" &&
        isFunction(init.arguments[0])
      ) {
        return init.arguments[0];
      }
      return undefined;
    }

    /**
     * The saving member an identifier was destructured from, renamed or not,
     * as mutate in const { mutate: send } = useMutation(…); else undefined.
     */
    function destructuredFrom(identifier) {
      const def = variableOf(identifier)?.defs[0];
      if (def?.type !== "Variable") return undefined;
      let value = def.name;
      if (value.parent?.type === "AssignmentPattern" && value.parent.left === value) {
        value = value.parent;
      }
      const property = value.parent;
      if (
        property?.type !== "Property" ||
        property.value !== value ||
        property.computed ||
        property.parent?.type !== "ObjectPattern"
      ) {
        return undefined;
      }
      const key = property.key.type === "Identifier" ? property.key.name : property.key.value;
      return typeof key === "string" && savingMembers.has(key) ? key : undefined;
    }

    /** Why an identifier that's called or passed on saves, if it does. */
    function savingName(identifier) {
      if (identifier?.type !== "Identifier") return undefined;
      const member = destructuredFrom(identifier);
      if (!member) return undefined;
      return member === identifier.name
        ? `uses ${member}`
        : `uses ${member}, as ${identifier.name}`;
    }

    /** The identifier a callee starts from: api in api.PUT, or the callee itself. */
    function rootOf(callee) {
      let node = callee;
      while (node.type === "MemberExpression") node = node.object;
      return node.type === "Identifier" ? node : undefined;
    }

    function returnsPromise(call) {
      const type = checker.getTypeAtLocation(services.esTreeNodeToTSNodeMap.get(call));
      const parts = type.isUnion() ? type.types : [type];
      return parts.some((t) => t.getProperty("then") !== undefined);
    }

    /** Why this node sends a request or saves, or undefined if it doesn't. */
    function requestIn(node) {
      if (
        node.type === "MemberExpression" &&
        !node.computed &&
        node.property.type === "Identifier" &&
        savingMembers.has(node.property.name) &&
        // Called or passed on, not read from, as in editing.save.reset().
        !(node.parent?.type === "MemberExpression" && node.parent.object === node)
      ) {
        return `uses ${node.property.name}`;
      }
      if (node.type !== "CallExpression") return undefined;
      const callee = node.callee;
      const destructured = savingName(callee) ?? node.arguments.map(savingName).find(Boolean);
      if (destructured) return destructured;
      if (callee.type === "Identifier" && callee.name === "fetch" && !variableOf(callee)?.defs[0]) {
        return "calls fetch";
      }
      const root = rootOf(callee);
      const from = root && importOf(root);
      if (from && apiModule.test(String(from.source.value)) && (!typed || returnsPromise(node))) {
        return `calls ${sourceCode.getText(callee)} from ${String(from.source.value)}`;
      }
      return undefined;
    }

    /**
     * Why a handler sends a request, if it does: anywhere in it, or in a
     * function of this file that it calls or is, once each.
     */
    function requestOf(handler) {
      const seen = new Set();
      const look = (node) => {
        if (!node || seen.has(node)) return undefined;
        seen.add(node);
        const why = requestIn(node);
        if (why) return why;
        if (node.type === "CallExpression" && node.callee.type === "Identifier") {
          const inCallee = look(functionOf(node.callee));
          if (inCallee) return inCallee;
        }
        for (const key of sourceCode.visitorKeys[node.type] ?? []) {
          const child = node[key];
          const children = Array.isArray(child) ? child : [child];
          for (const c of children) {
            if (c && typeof c.type === "string") {
              const why = look(c);
              if (why) return why;
            }
          }
        }
        return undefined;
      };
      if (handler.type === "Identifier") return savingName(handler) ?? look(functionOf(handler));
      return look(handler);
    }

    return {
      JSXAttribute(attribute) {
        if (attribute.name.type !== "JSXIdentifier") return;
        const prop = attribute.name.name;
        if (!changeHandler.test(prop) || notASettingChange.has(prop)) return;
        if (attribute.value?.type !== "JSXExpressionContainer") return;
        const what = requestOf(attribute.value.expression);
        if (what)
          context.report({ node: attribute, messageId: "instantSave", data: { prop, what } });
      },
    };
  },
};

export default {
  meta: { name: "lookout" },
  rules: { "no-instant-save": noInstantSave },
};
