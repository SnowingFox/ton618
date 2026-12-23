/**
 * Every topic an ad request can carry, word for word. ton618-server picks one from the reader's
 * message (server/internal/adtopic; a Go test keeps both lists the same), the web host sends
 * nothing that is not here, and the privacy page prints this list.
 */
export const AD_TOPICS: readonly string[] = [
  "Hosting and deploying a web app",
  "Databases for a web app",
  "User sign-in and authentication",
  "Online payments and subscriptions",
  "Building a mobile app",
  "Tools for building AI agents",
  "Automated testing for a web app",
  "Data analysis and dashboards",
  "Monitoring errors in a production app",
  "Building a website",
  "APIs and integrations",
  "Search for a website or app",
  "Sending email from an app",
  "File storage and uploads",
  "Continuous integration and delivery",
  "Code review and pull requests",
  "Cloud infrastructure",
  "Security testing for software",
  "Online shops and e-commerce",
  "Design tools and user interfaces",
  "Images and graphics",
  "Video editing and streaming",
  "Audio, speech and transcription",
  "Translation and localization",
  "Browser automation and web scraping",
  "Workflow automation",
  "Project management for a software team",
  "Documentation and technical writing",
  "Spreadsheets and documents",
  "Games and game development",
];
