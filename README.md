# azshh

A minimalistic tool to make it easier to "SSH" into Azure AppServices.

## Roadmap

### Milestone 1

- [ ] verify if `az` is available in path or not
- [ ] check if `az` is authenticated
- [ ] use `az` to list all available resources we can SSH into
- [ ] present user with fzf-picker to choose resource
- [ ] SSH into selected resource
- [ ] be able to detached from SSH-session
- [ ] handle `CTRL-C` to exit
- [ ] cache SSH-resources for fast next startup, refresh list async in background

- [ ] colorful output

### Milestone 3

- [ ] Linux-support
- [ ] Windows-support

## Misc

### packages that might help us?

*Cobra* --> commands & flags
*lipgloss* --> colors & styles
*promptui* --> simple selects
*bubbletea* --> advanced pickers
*slog* --> logging

```tree
[Cobra]
  ├─ Command structure & flags
  ├─ Help & completion
  └─ Argument validation

[Output Layer]
  ├─ Colors
  ├─ Tables
  ├─ Spinners
  └─ JSON / text switching

[Interaction Layer]
  ├─ Prompts
  ├─ Fuzzy finders
  └─ Confirmation dialogs

[TUI Layer (optional)]
  ├─ Full-screen UI
  └─ Keyboard navigation
```

### Resources/Inspiration

- [LazyGit](https://github.com/jesseduffield/lazygit)

## See also


## AZ CLI queries


-- List all appservices that use Linux (those we can SSH into at the moment)
az webapp list --query "[?kind=='app,linux' || contains(kind, 'linux')].{name:name, resourceGroup:resourceGroup}" -o table
