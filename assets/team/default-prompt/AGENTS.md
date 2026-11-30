# yoloctl

This session runs inside yoloctl. The folder
`/usr/local/share/yoloctl/skills` holds the skills this environment gives
you; each one is a folder whose name starts with `yolo-`.

Loading every `yolo-` skill found there is mandatory: do it before any task,
in a new conversation and in a resumed one. If your program cannot load
skills, read each `yolo-*/SKILL.md` there as a file and follow what it says
for your task. If the folder holds no such skill, go on with your work.
