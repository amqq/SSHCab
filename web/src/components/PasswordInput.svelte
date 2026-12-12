<script lang="ts">
  // Text field for SSH passwords, passphrases and script input values. The
  // contents are shown in plain text (no masking, no visibility toggle).
  // Password managers are told not to fill or save these fields.
  let {
    id,
    value = $bindable(''),
    placeholder = '',
    invalid = false,
  }: { id: string; value?: string; placeholder?: string; autocomplete?: AutoFill; invalid?: boolean } = $props();
</script>

<input {id} type="text" bind:value {placeholder} autocomplete="off" data-1p-ignore data-lpignore="true" aria-invalid={invalid} spellcheck="false" />
