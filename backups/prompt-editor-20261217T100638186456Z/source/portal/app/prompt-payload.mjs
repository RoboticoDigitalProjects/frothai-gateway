// History, migration inventory and server-owned fields must never travel back
// in an edit request. The server preserves them and publishes the next version.
export function promptPayload(form) {
  const variables = typeof form.variables === 'string'
    ? JSON.parse(form.variables) : (form.variables ?? {});
  if (!variables || typeof variables !== 'object' || Array.isArray(variables)) {
    throw new Error('Default variables must be a JSON object.');
  }
  const body = {name: form.name, variables};
  if (form.owner_service_id !== undefined) body.owner_service_id = form.owner_service_id;
  if (typeof form.messages_json === 'string' && form.messages_json.trim()) {
    const messages = JSON.parse(form.messages_json);
    if (!Array.isArray(messages) || messages.length === 0) {
      throw new Error('Message templates must contain at least one message.');
    }
    body.messages = messages.map(message => {
      if (!message || !['system', 'user', 'assistant'].includes(message.role)
          || typeof message.content !== 'string') {
        throw new Error('Each message must have a system, user or assistant role and text content.');
      }
      return {role: message.role, content: message.content};
    });
  } else {
    body.template = form.template;
    body.messages = null; // Explicitly remove any previous structured messages.
  }
  return body;
}
