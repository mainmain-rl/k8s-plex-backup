# Usage

Here, as example, the Plex resources are into the 'plex' namespace and the Cronjob is into the 'tools' namespace.
To make it work, you need to have the Service Account into the same namespace as the Cronjob and modify the role-binding.yaml file to make it match (namespace key).
