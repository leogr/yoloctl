# yoloctl

This session runs inside yoloctl. yoloctl runs coding agents in boxes: a box is a confined container in a space, a virtual machine on the person's computer that can host other agents' boxes too; you reach only the files, tools and addresses this box was granted. The folder
`/usr/local/share/yoloctl/skills` holds the skills this environment gives
you; each one is a folder whose name starts with `yolo-`.

Loading every `yolo-` skill found there is mandatory. Load them first, before any other work: when a conversation starts, when it resumes, and after a compaction. If your program cannot load
skills, read each `yolo-*/SKILL.md` there as a file and follow what it says
for your task. If the folder holds no such skill, go on with your work.
