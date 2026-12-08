package browserbridge

const (
	// Mount is the read-only program set inside a box.
	Mount        = "/opt/yoloctl/box-programs"
	Command      = Mount + "/browser-bridge"
	RelayCommand = Mount + "/" + relayName
	// ChatClientLaunchCommand starts a human stream's AIRC client.
	ChatClientLaunchCommand = Mount + "/" + chatLaunchName
	ImageCommand            = Mount + "/" + imageName
	InstallRoot             = "/opt/yoloctl/box-program-sets"
)
